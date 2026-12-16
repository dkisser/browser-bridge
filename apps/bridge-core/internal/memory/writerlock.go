// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"errors"
	"os"
)

// The writer lock is what turns "the daemon is the only writer" from a
// convention every caller has to remember into a property of the directory.
//
// Before it existed the trace stream had several processes writing to it —
// the daemon, `bridge memory learn`, `bench record` — and every one of them
// had to be trusted to behave: only the daemon may rotate (Options.OwnsRotation
// existed for that), the cursor has to be re-read before every pass so a stale
// copy does not replay records, and a second Manager's reads race a rotation
// that renumbers the lines underneath it. All of that complexity existed to
// keep multiple writers from colliding; refusing the second writer removes the
// collision instead of managing it.
//
// A Manager acquires this lock for its whole life. Read-only surfaces (the
// `memory show` / `list` / `history` commands, `bench record`'s trace window)
// do not: they open the files without a write handle and never touch the lock.
const writerLockFileName = "memory.lock"

// ErrWriterLocked reports that another live process holds the memory store.
// Callers that are invoked while the service is running (`bridge memory
// learn`) check for it so they can say what to do rather than surfacing a raw
// lock failure.
var ErrWriterLocked = errors.New("memory: another process owns the memory store")

type writerLock struct {
	f    *os.File
	path string
}
