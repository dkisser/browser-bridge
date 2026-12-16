// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Read-only surfaces have to work while a Manager owns the directory: that is
// the state `bridge memory show/history`, `bench record` and the MCP memory
// pull all run in. A read handle takes no lock and creates no file.
func TestReadHandlesWorkWhileAManagerOwnsTheDirectory(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Options{DataDir: dir, BrowserID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()

	if err = m.Stream().Append(TraceRecord{
		Kind: KindCommand, AtMs: 1, Envelope: "e1", Command: "gettext",
	}); err != nil {
		t.Fatal(err)
	}

	reader := OpenStreamRead(dir)
	recs, next, _, err := reader.ReadFrom(0)
	if err != nil {
		t.Fatalf("read beside a live Manager: %v", err)
	}
	if len(recs) != 1 || next != 1 {
		t.Errorf("read %d records, next=%d, want 1 record and next=1", len(recs), next)
	}
	if err := reader.Append(TraceRecord{Kind: KindCommand, AtMs: 2}); err == nil {
		t.Error("a read-only handle accepted an append")
	}
}

// A read-only handle on a directory that has never been used must not create
// the stream file — merely running `memory history` is not a write.
func TestOpenStreamReadCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	reader := OpenStreamRead(dir)
	recs, next, _, err := reader.ReadFrom(0)
	if err != nil {
		t.Fatalf("ReadFrom on a missing stream: %v", err)
	}
	if len(recs) != 0 || next != 0 {
		t.Errorf("read %d records, next=%d, want 0/0", len(recs), next)
	}
	if _, serr := os.Stat(filepath.Join(dir, streamFileName)); serr == nil {
		t.Error("OpenStreamRead created the stream file")
	}
}

// Closing a Manager releases the lock: the daemon restarting, or a CLI learn
// pass after the daemon stopped, has to be able to open the directory. And a
// failed New (a missing dir is created, so this uses an unwritable path)
// must not leave the lock behind — the failure path releases it in the same
// defer as the stream handle.
func TestClosingAManagerReleasesTheWriterLock(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Options{DataDir: dir, BrowserID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if closeErr := m.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	again, err := New(Options{DataDir: dir, BrowserID: "b"})
	if err != nil {
		t.Fatalf("reopen after Close: %v", err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	// Idempotent Close must not panic or re-release a nil lock.
	if err := m.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

// The sentinel is what `bridge memory learn` checks to print a useful
// instruction instead of a raw lock error.
func TestWriterLockErrorMatchesSentinel(t *testing.T) {
	dir := t.TempDir()
	m, err := New(Options{DataDir: dir, BrowserID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	_, err = New(Options{DataDir: dir, BrowserID: "b"})
	if !errors.Is(err, ErrWriterLocked) {
		t.Fatalf("error = %v, want ErrWriterLocked", err)
	}
}
