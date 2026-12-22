// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The guide is a human-written file beside the cards. ADR-0064 removed the
// injection that used to ride it into the agent’s context; what is left is
// the file, its size cap, its naming and the flag on the landing’s memory
// pointer that says one exists.

func writeGuide(t *testing.T, dir, host, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "guides"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(GuidePath(dir, host), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadGuideMissingIsEmptyNotError(t *testing.T) {
	guide, err := ReadGuide(t.TempDir(), "mail.example.com")
	if err != nil {
		t.Fatalf("a host without a guide is the normal state, not an error: %v", err)
	}
	if guide != "" {
		t.Errorf("expected no guide, got %q", guide)
	}
}

func TestReadGuideReturnsTheFile(t *testing.T) {
	dir := t.TempDir()
	writeGuide(t, dir, "mail.example.com", "# mail.example.com\n\nLayout notes.\n")
	guide, err := ReadGuide(dir, "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if guide != "# mail.example.com\n\nLayout notes.\n" {
		t.Errorf("guide came back changed: %q", guide)
	}
}

func TestGuidePathSharesTheCardNaming(t *testing.T) {
	// A host that needs escaping must land on the same basename its card
	// would, or `memory show <host>` and the file on disk disagree.
	got := GuidePath("/data", "localhost:8080")
	want := filepath.Join("/data", "guides", "localhost%3A8080.md")
	if got != want {
		t.Errorf("GuidePath = %q, want %q", got, want)
	}
}

func TestReadGuideCapsAtALineBoundary(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("x", 100) + "\n"
	var b strings.Builder
	for len(b.String()) < MaxGuideBytes+100 {
		b.WriteString(line)
	}
	writeGuide(t, dir, "big.example.com", b.String())

	guide, err := ReadGuide(dir, "big.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(guide, "(truncated — guide is ") {
		t.Errorf("an over-cap guide must say it was truncated:\n%.120s", guide)
	}
	// The cut is at a newline: body plus that newline is a prefix of the file.
	body, _, _ := strings.Cut(guide, "\n(truncated")
	if !strings.HasPrefix(b.String(), body+"\n") {
		t.Errorf("the cut did not land on a line boundary")
	}
	if len(body) > MaxGuideBytes {
		t.Errorf("body past the cap: %d bytes", len(body))
	}
}

// An empty file is not a guide: the pointer says a human wrote something.
func TestGuideExistsReportsOnlyAHostThatHasOne(t *testing.T) {
	dir := t.TempDir()
	if GuideExists(dir, "mail.example.com") {
		t.Error("a host without a guide reported one")
	}
	writeGuide(t, dir, "mail.example.com", "# mail.example.com\n")
	if !GuideExists(dir, "mail.example.com") {
		t.Error("a host with a guide reported none")
	}
	writeGuide(t, dir, "empty.example.com", "")
	if GuideExists(dir, "empty.example.com") {
		t.Error("an empty guide file reported a guide")
	}
}

// newGuideTestManager builds the Manager directly rather than through
// newTestManager, because these tests must write the guide into the same data
// directory the manager reads — and Store().Dir() is the cards/ subdirectory,
// not the data directory.
func newGuideTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := New(Options{DataDir: dir, BrowserID: "test"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, dir
}

// The pointer is the only place the guide is announced now, and it says
// whether one exists — never what it says.
func TestTheLandingPointerSaysWhetherAGuideExists(t *testing.T) {
	m, dir := newGuideTestManager(t)
	withGuide := "example.test"
	withoutGuide := "example.org"
	seedCard(t, m, withGuide)
	seedCard(t, m, withoutGuide)
	writeGuide(t, dir, withGuide, "# example.test\n")

	p := m.LandingPointer("navigate", withGuide, 1)
	if p == nil {
		t.Fatal("a host with a learned strategy produced no pointer")
	}
	if !p.Guide {
		t.Error("the pointer did not say that a guide exists")
	}

	q := m.LandingPointer("navigate", withoutGuide, 1)
	if q == nil {
		t.Fatal("a host with a learned strategy produced no pointer")
	}
	if q.Guide {
		t.Error("the pointer claimed a guide that does not exist")
	}
}
