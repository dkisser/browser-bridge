// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// The stream is ADR-0020: one typed append-only file that the Trace, the card
// revision log and the learner's own bookkeeping are all written to, so a card
// and the evidence behind it can never drift apart — they are the same file,
// read at different offsets.
//
// Two properties are load-bearing and both come from the "single file" choice:
//
//   - Appends are single O_APPEND writes of a whole line. A crash mid-write
//     leaves a torn final line, which the reader skips; it cannot leave a hole,
//     because nothing else writes this file and nothing rewrites it.
//   - The reader tolerates that torn line rather than failing. A learner that
//     refuses to start because the daemon was killed while recording is a
//     learner that stops learning exactly when something went wrong.

const streamFileName = "stream.jsonl"

// rotatedStreamName is the one previous generation. Two would be tidier and
// cost more than they are worth: the audit surface a human reads is the recent
// one, and the learner rebuilds any card it needs from the current file alone.
const rotatedStreamName = "stream.jsonl.1"

// streamRotateBytes is when the active file is rolled over. Without a ceiling
// the stream is the one artefact in this package that grows forever: cards are
// bounded, failures are bounded, the benchmark log is a human's own file — but
// this one grows with every call forever, and ReadFrom scans it from byte 0 on
// every pass, so both the disk and the idle CPU cost of the control plane are
// a function of how long it has been running.
const streamRotateBytes = 16 << 20

// Stream is the append-only log. It is safe for concurrent use: Appends come
// from the router's command and response paths, and ReadCursor from the
// background learner.
type Stream struct {
	mu   sync.Mutex
	path string
	f    *os.File
	// rotated is the previous generation, kept so `memory history` and
	// Revisions still see the records the rotation moved out of the way.
	rotated string
	// lastByte records whether the previous append ended the file on a newline,
	// so a torn tail left by a crash is closed off before the next record is
	// added. Without it, the next append concatenates onto the partial line and
	// both records are destroyed instead of one.
	lastByte byte
}

// OpenStream opens (creating if needed) the stream under dir. The parent dir
// must already exist; the caller owns the 0700 data dir (ADR-0017).
func OpenStream(dir string) (*Stream, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("memory: create stream dir: %w", err)
	}
	path := filepath.Join(dir, streamFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("memory: open stream: %w", err)
	}
	s := &Stream{path: path, f: f, lastByte: '\n'}
	// A stream that already exists may have been left torn by a crash. Only
	// then does lastByte become something other than a newline; the default
	// must be '\n' so the first append to a new file is not preceded by a
	// spurious blank line.
	if info, serr := f.Stat(); serr == nil && info.Size() > 0 {
		if last, lerr := readLastByte(path); lerr == nil {
			s.lastByte = last
		}
	}
	// Adopt a generation a *previous* process rotated out of the way.
	//
	// Rotation is a property of the directory, not of whichever process
	// happened to be holding the file, and Rotate only ever ran from the
	// daemon's own startup path. So a stream opened by a later process saw
	// neither the retained generation nor the combined line numbering the
	// cursor is written in: ReadFrom built a one-element path list, and the
	// persisted cursor indexed a file that no longer held those lines, clamped
	// to itself, and froze the learner for the life of the process. Discovering
	// the sibling here is what makes a restart pick up where the last one left
	// off.
	s.rotated = existingRotation(dir)
	return s, nil
}

// OpenStreamRead opens the stream for reading only. It creates nothing, opens
// no descriptor and does not take the writer lock: the reader surfaces (`bridge
// memory history`, `memory show --resolve`'s last-page scan, the bench's live
// trace window) must work while the daemon owns the directory, and must never
// create an empty stream file just by being invoked.
//
// A Stream from here has no append handle, so Append fails with the same
// "closed stream" error closing a writer does. ReadFrom and Stamp only need
// the path and the retained generation, both of which are resolved here.
func OpenStreamRead(dir string) *Stream {
	return &Stream{
		path:     filepath.Join(dir, streamFileName),
		rotated:  existingRotation(dir),
		lastByte: '\n',
	}
}

// existingRotation reports the retained generation in dir, or "" if there is
// none. A stat error of any kind reads as "no rotation": the active stream is
// still perfectly usable without it, so a failure to look must not be a
// failure to open.
func existingRotation(dir string) string {
	rotated := filepath.Join(dir, rotatedStreamName)
	if info, err := os.Stat(rotated); err != nil || info.IsDir() {
		return ""
	}
	return rotated
}

func readLastByte(path string) (byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return '\n', nil
	}
	buf := make([]byte, 1)
	if _, err := f.ReadAt(buf, info.Size()-1); err != nil {
		return 0, err
	}
	return buf[0], nil
}

// Append writes one record. The whole line is written in a single call so that
// concurrent appenders interleave at line granularity, not byte granularity.
func (s *Stream) Append(rec TraceRecord) error {
	if rec.AtMs == 0 {
		rec.AtMs = nowMs()
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("memory: marshal record: %w", err)
	}
	data = append(data, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return errors.New("memory: append to a closed stream")
	}
	// Close off a torn line from a previous crash before adding to it. The
	// partial record is lost — it was never durable — but the record being
	// written now survives, which is the whole point.
	if s.lastByte != '\n' {
		if _, werr := s.f.Write([]byte{'\n'}); werr != nil {
			return fmt.Errorf("memory: close torn stream line: %w", werr)
		}
	}
	n, err := s.f.Write(data)
	if err != nil {
		return fmt.Errorf("memory: append record: %w", err)
	}
	if n > 0 {
		s.lastByte = data[n-1]
	}
	return nil
}

// StreamStamp is a cheap fingerprint of exactly the bytes ReadFrom would read:
// the active file and the one retained generation. Two stamps being equal means
// a full re-read cannot produce a different answer, which is what makes it a
// cache key (ADR-0039).
//
// Rotation is covered because it does not change the active file's size — it
// renames it and creates a fresh one — so a stamp built from the active file
// alone would go stale the moment a rotation happened and keep serving a digest
// from a generation that had just been moved aside.
//
// The rotated half is also the only filesystem-derived signal that a rotation
// happened, which is what makes it the right basis for invalidating a scan
// cursor: ReadFrom's line indices are global across the retained generation and
// the active file, so a rotation renumbers every index a reader was holding. A
// counter on the Stream handle would not do — the handle that rotates and the
// handle that reads are the same in production but need not be, and ADR-0036
// already established that a second Manager over the live directory is a real
// situation rather than a hypothetical one.
type StreamStamp struct {
	ActiveSize int64
	// Nanoseconds, and named for it. A field called *Ms holding UnixNano is a
	// trap: TraceRecord.AtMs is milliseconds, so a reader comparing the two —
	// which is the obvious thing to do when both say "millisecond timestamp" —
	// gets a value 10^6 too large and concludes the cache never invalidates.
	ActiveModNs  int64
	RotatedSize  int64
	RotatedModNs int64
}

// Stamp reports the current fingerprint. It stats two files and does not read
// them, which is the entire point: the alternative is the full decode that
// Stamp exists to avoid.
//
// The retained generation is stat'ed by *path*, not by the handle's rotated
// field. A read-only handle (OpenStreamRead) is constructed after some
// rotation may already have happened, and a handle that never rotated has an
// empty rotated field, so it would report no generation and a reader holding a
// cache keyed on the stamp would never learn that indices had been renumbered.
// Rotate always renames to this fixed name, so the path is knowable without
// having rotated.
func (s *Stream) Stamp() StreamStamp {
	s.mu.Lock()
	path := s.path
	s.mu.Unlock()

	var st StreamStamp
	if fi, err := os.Stat(path); err == nil {
		st.ActiveSize, st.ActiveModNs = fi.Size(), fi.ModTime().UnixNano()
	}
	rotatedPath := filepath.Join(filepath.Dir(path), rotatedStreamName)
	if fi, err := os.Stat(rotatedPath); err == nil {
		st.RotatedSize, st.RotatedModNs = fi.Size(), fi.ModTime().UnixNano()
	}
	return st
}

// ReadFrom returns every record from line index `from` (0-based) to the end of
// the file, and the index one past the last line it could account for.
//
// The reader distinguishes two kinds of unreadable line, and the difference
// matters:
//
//   - A final line with no terminating newline is a *torn tail*: the daemon died
//     mid-append. The next append will complete it, so the cursor stops *before*
//     it and the next pass picks it up.
//   - A newline-terminated line that will not parse is *corruption*. Skipping it
//     and moving on is the only way the learner keeps making progress; stalling
//     on it would mean one bad byte stopped all learning forever.
func (s *Stream) ReadFrom(from int64) (recs []TraceRecord, next int64, skipped int, err error) {
	// Deliberately NOT holding the write mutex. This scans the whole file, and
	// the appenders are the router's command and response paths — holding the
	// lock here would make every browser call wait on a full-file read of a log
	// that is never rotated. Safety does not need it: the file is append-only,
	// so a concurrent Append either lands before our EOF (we read it, and the
	// card write that follows still happens before the cursor moves) or after
	// (we pick it up next pass). The torn-tail check below is what makes a
	// half-written trailing line safe to read concurrently.
	s.mu.Lock()
	paths := []string{s.path}
	if s.rotated != "" {
		paths = append([]string{s.rotated}, paths...)
	}
	s.mu.Unlock()

	var (
		idx      int64
		skippedN int
	)
	for _, path := range paths {
		got, upTo, miss, rerr := s.readFile(path, from, idx)
		if rerr != nil {
			return nil, from, skipped, rerr
		}
		recs = append(recs, got...)
		skippedN += miss
		if upTo > idx {
			idx = upTo
		}
	}
	// An empty stream, or one with nothing at or after `from`, has to hand back
	// exactly what was asked for: the learner stops on `next <= from`, and a
	// next below from would look like it had consumed records it never read.
	next = idx
	if next < from {
		next = from
	}
	return recs, next, skipped + skippedN, nil
}

// readFile reads one generation, numbering its lines from base. `idx` is the
// absolute line number of this file's first line.
func (s *Stream) readFile(path string, from, base int64) (recs []TraceRecord, next int64, skipped int, err error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, base, 0, nil
		}
		return nil, base, 0, fmt.Errorf("memory: read stream: %w", err)
	}
	defer func() { _ = f.Close() }()

	r := bufio.NewReaderSize(f, 64*1024)
	var idx int64
	for {
		line, rerr := r.ReadBytes('\n')
		if len(line) == 0 && rerr != nil {
			// Clean EOF.
			break
		}
		complete := rerr == nil // ReadBytes only errors with data when there is no newline
		if !complete {
			// Torn tail: stop without consuming it.
			break
		}
		body := bytes.TrimRight(line, "\n")
		// Absolute line number, so a caller whose cursor counted through the
		// previous generation still lands in the right place.
		if base+idx >= from {
			var rec TraceRecord
			if uerr := json.Unmarshal(body, &rec); uerr != nil {
				skipped++
			} else {
				recs = append(recs, rec)
			}
		}
		idx++
		next = base + idx
		if rerr != nil {
			break
		}
	}
	return recs, next, skipped, nil
}

// Rotate rolls the active file over to the single retained generation and
// starts a fresh one. It is a no-op unless the stream is over the ceiling.
//
// The rotation used to also wait for the learner to have consumed the file, so
// that moving it aside could not renumber a record a reader was about to look
// for. There is no learner now (ADR-0064 stopped the passive one), so nothing
// holds a cursor into the stream and the condition had nothing left to
// protect. The readers — `bridge memory history`, `bench record` and the
// audit trail — read the retained generation and the active file as one
// numbered sequence.
//
// The oldest records are dropped by the rollover, and that is the point of a
// ceiling: the stream is a bounded log, not an archive.
func (s *Stream) Rotate() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	fi, err := s.f.Stat()
	if err != nil || fi.Size() < streamRotateBytes {
		return false, nil
	}

	rotated := filepath.Join(filepath.Dir(s.path), rotatedStreamName)
	// The rename comes first, and the old handle stays open across it.
	//
	// This used to close s.f, then rename, then reopen — and the reopen is
	// fallible (a read-only remount, ENOSPC, EMFILE). On that path the function
	// returned with s.f a closed, non-nil *os.File: Append's guard is
	// `if s.f == nil`, so it passed, every later write returned "file already
	// closed", and commands, results and card_shown records stopped being
	// written for the rest of the process's life with one log line per command
	// and no recovery. Rotate's own s.f.Stat() failed from then on too.
	//
	// Renaming under the open handle is safe on the platforms this runs on, and
	// os.Rename replaces the destination atomically, so the unlink the old code
	// did first — which destroyed the retained generation before the rename
	// could fail — is gone as well.
	if rerr := os.Rename(s.path, rotated); rerr != nil {
		return false, fmt.Errorf("memory: rotate stream: %w", rerr)
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		// Put it back, so a failed rotation leaves the stream exactly as it
		// was rather than half-moved with no active file.
		if backErr := os.Rename(rotated, s.path); backErr != nil {
			return false, fmt.Errorf("memory: reopen stream: %w (and rolling the rename back failed: %v)", err, backErr)
		}
		return false, fmt.Errorf("memory: reopen stream: %w", err)
	}
	// Only now is the old descriptor retired. A close error here is reported
	// but not fatal: the new handle is already in place and the stream works.
	cerr := s.f.Close()
	s.f = f
	s.rotated = rotated
	s.lastByte = '\n'
	if cerr != nil {
		return true, fmt.Errorf("memory: close rotated stream: %w", cerr)
	}
	return true, nil
}

// Close releases the append handle.
func (s *Stream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}

// Cursor is the learner's position in the stream: a line index, persisted so a
// restarted daemon does not re-learn everything and does not skip anything.
type Cursor struct {
	Line int64 `json:"line"`
	mu   sync.Mutex
	path string
}

const cursorFileName = "learner.cursor"

// LoadCursor reads the cursor, defaulting to 0 for a first run or an unreadable
// file. A corrupt cursor is not fatal: re-learning from the start is
// idempotent, so the safe failure is to do more work, not less.
func LoadCursor(dir string) *Cursor {
	c := &Cursor{path: filepath.Join(dir, cursorFileName)}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return c
	}
	var onDisk struct {
		Line int64 `json:"line"`
	}
	if err := json.Unmarshal(data, &onDisk); err == nil && onDisk.Line >= 0 {
		c.Line = onDisk.Line
	}
	return c
}

// Get reports the learner's position, re-reading the file first.
//
// The file is the truth, not the in-memory copy: the writer lock means only
// one Manager exists at a time, but a Manager is created afresh each time its
// process starts (the daemon after a restart, a CLI pass after the daemon
// stopped), and the persisted cursor is how the next one resumes instead of
// re-consuming records applySegment would then *increment* a second time.
func (c *Cursor) Get() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if onDisk, ok := c.readOnDisk(); ok && onDisk > c.Line {
		c.Line = onDisk
	}
	return c.Line
}

// readOnDisk reports the persisted position, and whether it could be read. A
// missing or unparseable file reads as "no opinion" rather than as zero, so a
// corrupt cursor is left alone instead of rewinding the learner to the start.
func (c *Cursor) readOnDisk() (int64, bool) {
	data, err := os.ReadFile(c.path)
	if err != nil {
		return 0, false
	}
	var onDisk struct {
		Line int64 `json:"line"`
	}
	if err := json.Unmarshal(data, &onDisk); err != nil || onDisk.Line < 0 {
		return 0, false
	}
	return onDisk.Line, true
}

// Set advances the cursor. Writing it before the derived cards are durable
// would lose work on a crash between the two, so the learner calls this only
// after its writes have landed.
// Monotonic: a Set that would move the cursor backwards is ignored.
//
// The writer lock already rules out two processes holding a Cursor at once;
// the monotonic check stays because the file is the authority a new process
// reads at construction while an older in-memory copy can still lag behind a
// write this process made (or a crash left on disk). Refusing the write costs
// a redundant read; allowing it costs a corrupted card.
//
// The invariant this depends on is that the cursor never legitimately moves
// backwards. It held before this check and it holds now that a rotation does
// not reset it: after a rename the combined line count is unchanged, so the
// position is still the right one.
func (c *Cursor) Set(line int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if onDisk, ok := c.readOnDisk(); ok && line < onDisk {
		c.Line = onDisk
		return nil
	}
	data, err := json.Marshal(struct {
		Line int64 `json:"line"`
	}{Line: line})
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("memory: write cursor: %w", err)
	}
	if err := os.Rename(tmp, c.path); err != nil {
		return fmt.Errorf("memory: replace cursor: %w", err)
	}
	// Only now, with the file actually replaced, is the in-memory value
	// allowed to move. Updating it first would let a failed write leave the
	// learner believing it had consumed records it still has to read.
	c.Line = line
	return nil
}

var _ io.Closer = (*Stream)(nil)
