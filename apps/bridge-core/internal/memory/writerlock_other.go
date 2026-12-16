// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly)

package memory

import (
	"fmt"
	"os"
	"path/filepath"
)

// acquireWriterLock on platforms without flock falls back to an exclusive
// create. It enforces the same single-writer rule, at the cost that a killed
// process leaves the lock file behind and the caller has to remove it; those
// platforms are not release targets, and refusing a second writer is still
// better than allowing one.
func acquireWriterLock(dataDir string) (*writerLock, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("memory: create data dir: %w", err)
	}
	path := filepath.Join(dataDir, writerLockFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return nil, fmt.Errorf("%w (lock %s exists; remove it if the previous process crashed)", ErrWriterLocked, path)
		}
		return nil, fmt.Errorf("memory: open writer lock: %w", err)
	}
	_, _ = f.WriteString(fmt.Sprintf("%d\n", os.Getpid()))
	return &writerLock{f: f, path: path}, nil
}

func releaseWriterLock(l *writerLock) error {
	if l == nil || l.f == nil {
		return nil
	}
	cerr := l.f.Close()
	l.f = nil
	rerr := os.Remove(l.path)
	if cerr != nil {
		return cerr
	}
	if rerr != nil && !os.IsNotExist(rerr) {
		return rerr
	}
	return nil
}
