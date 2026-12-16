// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package memory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// acquireWriterLock takes the exclusive flock for dataDir. The kernel drops
// the lock when the process exits (including on a crash), which is the reason
// to prefer flock over an O_EXCL lock file on the platforms that have it: a
// killed daemon must not leave a stale lock that disables memory until someone
// deletes a file by hand.
func acquireWriterLock(dataDir string) (*writerLock, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("memory: create data dir: %w", err)
	}
	path := filepath.Join(dataDir, writerLockFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("memory: open writer lock: %w", err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("%w (lock %s is held by another process; is the service running?)", ErrWriterLocked, path)
		}
		return nil, fmt.Errorf("memory: lock writer file: %w", err)
	}
	// Record the holder for diagnostics. Neither write is load-bearing: the
	// lock is the file descriptor, not the contents, so a failed write does
	// not weaken the guarantee.
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return &writerLock{f: f, path: path}, nil
}

func releaseWriterLock(l *writerLock) error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
