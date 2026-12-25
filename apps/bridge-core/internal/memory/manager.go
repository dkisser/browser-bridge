// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"fmt"
	"maps"
	"sync"
	"unicode/utf8"

	"browser-bridge/internal/core"
)

// Manager is the control plane's self-learning collaborator: the thing the
// router calls on every command and every result.
//
// The live knowledge layer handles read strategies and feedback. It records
// (ADR-0018), it hands a pointer to what it knows back on a landing
// (ADR-0064), and the store holds the strategies a pull serves.
//
// What it no longer does is learn by itself. The passive learner that read
// the trace and wrote a card has stopped (ADR-0064): learning is now one
// path — an operation issues an operation_id, explicit feedback creates a
// candidate, an explicit adoption through a Recall ID plus a semantic
// success verifies it. The trace is still written (ADR-0020), because it is
// the raw material any of that can be re-derived from.
//
// The rule that governs the whole file: nothing here may fail a command. Every
// method is best-effort and swallows its own errors, because a learning system
// that can break the browser it is watching has made itself worse than useless.
type Manager struct {
	live   liveKnowledge
	stream *Stream
	store  *Store
	logf   func(format string, args ...any)
	// skipped remembers the stored strategies that were dropped because they
	// no longer pass the admission rules, so the drop is logged once per
	// strategy instead of on every observation (ADR-0065).
	skipped sync.Map
	// dataDir is Options.DataDir, kept because the store only knows its own
	// cards/ subdirectory and the guides live beside it (ADR-0034).
	dataDir string
	// lock is the directory's single-writer lock, held from New until Close.
	// A Manager is the only writer of the stream and cards: every other
	// surface is a reader. See writerlock.go for why the lock replaced
	// the ownership flag and the second-Manager paths.
	lock *writerLock

	mu sync.Mutex
	// inflight carries a command's host and arguments from RecordCommand to
	// RecordResult, and is cleared as each result lands.
	//
	// "Cleared as each result lands" was the whole of the bound, and it is not
	// one: three router paths drop a command without ever producing a result —
	// send-to-extension fails, the MCP sendCommand timeout calls RemoveRoute, and
	// the client disconnects. Every one of those strands an entry for as long as
	// the daemon lives, and the timeout path makes it routine rather than
	// exotic. So the map is capped and evicts the oldest, which loses a record
	// nobody is going to read rather than growing without bound.
	inflight map[string]inflightCmd
	// inflightOrder is the insertion order, for that eviction.
	inflightOrder []string
	// browserID is the profile cards are attributed to (ADR-0019's
	// per-browser annotation).
	browserID string

	// Trace writes are handed to a single writer goroutine through a bounded
	// queue instead of being done inline on the router's command/response
	// paths. The router calls Record* before dispatch and before returning a
	// response; a slow disk or a large snapshot digest must not delay the
	// browser command it is only observing. Overflow drops the trace record
	// (the learning signal) and never the command.
	writeMu       sync.Mutex
	writeCh       chan traceWrite
	writerDone    chan struct{}
	writeClosed   bool
	droppedWrites int64
}

// traceWriteItem is one queued append, or a barrier (barrier != nil) used to
// wait until every record enqueued before it has hit the file.
type traceWrite struct {
	rec     TraceRecord
	barrier chan struct{}
}

const traceQueueSize = 4096

type inflightCmd struct {
	args map[string]any
}

// maxInflight caps the stranded-command map. A browser session issues commands
// in the hundreds, not the tens of thousands, so this is generous enough that a
// live command is never the thing evicted, and small enough that a leak is
// bounded rather than merely slow.
const maxInflight = 4096

// maxTabs caps the live page map the observation side keeps. A browser
// session works with tabs in the tens, so this is generous; the eviction is
// safe because a forgotten tab reads as "no host known yet", which is the
// state every fresh tab is in anyway. It is the same trade maxInflight makes,
// for the same reason: a leak that is bounded beats one that is merely slow.
const maxTabs = 4096

// Options configures a Manager.
type Options struct {
	DataDir   string
	BrowserID string
	Logf      func(format string, args ...any)
}

// rotateStream rolls the stream over when it has outgrown its ceiling.
//
// The rotation used to wait for the learner to have consumed the file, so
// moving it aside could not renumber a record a reader was about to look for.
// There is no learner now (ADR-0064 stopped the passive one), so nothing
// holds a cursor into the stream and the condition has nothing left to
// protect: the readers are `bridge memory history`, `bench record` and the
// audit trail, and each of them reads the retained generation and the active
// file together.
//
// Called when the manager opens, and nowhere else. The periodic check the
// old code had — "after every learn pass" — went with the passive learner
// (ADR-0064), so the ceiling is now enforced at the start of a process
// rather than during it: a daemon that stays up for a week keeps writing to
// the active file until it is restarted, and the rotation at that restart
// moves the previous generation aside.
//
// Only a Manager can call this, and only one Manager exists per data directory
// (writerlock.go), so the rotation cannot race another writer's handle.
func rotateStream(stream *Stream, logf func(string, ...any)) {
	rotated, err := stream.Rotate()
	if err != nil {
		logf("memory: rotate stream: %v", err)
		return
	}
	if !rotated {
		return
	}
	logf("memory: rotated the trace stream")
}

// New builds a Manager over $BB_HOME/data.
func New(opts Options) (*Manager, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	// The lock comes first: a second Manager must be refused before it opens
	// (and possibly creates) anything in a directory another process owns.
	lock, err := acquireWriterLock(opts.DataDir)
	if err != nil {
		return nil, err
	}
	stream, err := OpenStream(opts.DataDir)
	if err != nil {
		_ = releaseWriterLock(lock)
		return nil, err
	}
	// OpenStream holds an append handle for the life of the manager, so a
	// failure on any later step has to release it. Without this the handle was
	// dropped on the floor and leaked: the caller treats the error as
	// recoverable — app.go logs "self-learning disabled" and runs anyway — so
	// the daemon lived on with an unclosed append handle, reachable whenever
	// data/cards exists as a regular file or the data dir turns read-only
	// between the two opens. The writer lock has to be released on the same
	// path, or one failed start would disable memory for every later attempt.
	ok := false
	defer func() {
		if !ok {
			_ = stream.Close()
			_ = releaseWriterLock(lock)
		}
	}()
	store, err := OpenStore(opts.DataDir)
	if err != nil {
		return nil, err
	}
	// Roll the stream over if it has outgrown its ceiling. See rotateStream
	// for why nothing has to have consumed it first.
	rotateStream(stream, logf)
	ok = true
	m := &Manager{
		stream:     stream,
		store:      store,
		logf:       logf,
		lock:       lock,
		dataDir:    opts.DataDir,
		inflight:   make(map[string]inflightCmd),
		browserID:  opts.BrowserID,
		writeCh:    make(chan traceWrite, traceQueueSize),
		writerDone: make(chan struct{}),
	}
	go m.writeLoop()
	return m, nil
}

// writeLoop is the single consumer of the trace queue. Records are appended
// in arrival order; barriers acknowledge that everything before them is on
// disk so a reader in this process never races a still-buffered trace.
func (m *Manager) writeLoop() {
	defer close(m.writerDone)
	for item := range m.writeCh {
		if item.barrier != nil {
			close(item.barrier)
			continue
		}
		if err := m.stream.Append(item.rec); err != nil {
			m.logf("memory: append trace record: %v", err)
		}
	}
}

// enqueueTrace hands a record to the writer without blocking the caller. A
// full queue drops the record: losing an observation is preferable to making
// a browser command wait on the learning system.
func (m *Manager) enqueueTrace(rec TraceRecord) {
	if m == nil {
		return
	}
	m.writeMu.Lock()
	if m.writeClosed {
		m.writeMu.Unlock()
		return
	}
	select {
	case m.writeCh <- traceWrite{rec: rec}:
		m.writeMu.Unlock()
	default:
		m.droppedWrites++
		n := m.droppedWrites
		m.writeMu.Unlock()
		if n == 1 || n%1000 == 0 {
			m.logf("memory: trace queue full, dropped %d record(s)", n)
		}
	}
}

// flushTrace waits until every record enqueued so far has been written. It is
// the barrier every in-process reader of the stream sits behind.
func (m *Manager) flushTrace() {
	if m == nil || m.writeCh == nil {
		return
	}
	done := make(chan struct{})
	m.writeMu.Lock()
	if m.writeClosed {
		m.writeMu.Unlock()
		<-m.writerDone
		return
	}
	m.writeCh <- traceWrite{barrier: done}
	m.writeMu.Unlock()
	<-done
}

// Store exposes the card store for `bridge memory`.
func (m *Manager) Store() *Store { return m.store }

// Stream exposes the append-only stream for `bridge memory history`.
func (m *Manager) Stream() *Stream {
	m.flushTrace()
	return m.stream
}

// RecordCommand records the outbound half of a call. Called by the router for
// every command from every adapter, so the trace covers CLI traffic as well as
// MCP traffic.
func (m *Manager) RecordCommand(envelopeID, command, host string, tabID int, args map[string]any) {
	if m == nil {
		return
	}
	redacted := redactArgs(command, args)
	rec := TraceRecord{
		Kind:     KindCommand,
		Envelope: envelopeID,
		// Reduced at the point it enters the trace, not at each of the three
		// places a card renders it. The stream is the raw material for the
		// card and for `memory history`, so a name that never lands here cannot
		// be quoted in one place and forgotten in another. See safeCommand.
		Command: safeCommand(command),
		TabID:   tabID,
		Browser: m.browserID,
		Host:    host,
		Args:    redacted,
		AtMs:    nowMs(),
	}
	m.enqueueTrace(rec)
	m.mu.Lock()
	m.inflight[envelopeID] = inflightCmd{args: redacted}
	m.inflightOrder = append(m.inflightOrder, envelopeID)
	for len(m.inflightOrder) > maxInflight {
		oldest := m.inflightOrder[0]
		m.inflightOrder = m.inflightOrder[1:]
		delete(m.inflight, oldest)
	}
	m.mu.Unlock()
}

// RecordRouterError records a payload the control plane synthesized itself.
//
// It goes into the trace with KindRouterError — the kind the reader already
// knows about — and never into a card's knowledge. See core.MemoryHook for
// why the two are separate: a browser that is not connected is not a fact
// about the site the tab happens to be on.
//
// The record is deliberately minimal. No args lookup (the command did not
// execute), no payload magnitude (a synthesized error body is a handful of
// bytes and says nothing about a page), and no soft-failure gate (that rule is
// about reads).
func (m *Manager) RecordRouterError(envelopeID, command, host string, tabID int, p core.ResponsePayload) {
	if m == nil {
		return
	}
	rec := TraceRecord{
		Kind:     KindRouterError,
		AtMs:     nowMs(),
		Envelope: envelopeID,
		Command:  safeCommand(command),
		TabID:    tabID,
		Browser:  m.browserID,
		Host:     host,
		Outcome:  OutcomeError,
		ErrCode:  errCode(p.Error),
	}
	m.enqueueTrace(rec)
}

// RecordResult records the inbound half. This is the extension's answer about
// the page — see RecordRouterError for the payloads the control plane mints
// for itself.
func (m *Manager) RecordResult(envelopeID, command, host string, tabID int, p core.ResponsePayload) {
	if m == nil {
		return
	}
	rec := TraceRecord{
		Kind:     KindResponse,
		AtMs:     nowMs(),
		Envelope: envelopeID,
		Command:  safeCommand(command),
		TabID:    tabID,
		Browser:  m.browserID,
		Host:     host,
		Outcome:  OutcomeOK,
	}
	if p.Error != "" || p.Status == "error" {
		rec.Outcome = OutcomeError
		// The code, never the message: `error` on the wire is the extension's
		// `err.message`, and the not-found one quotes the selector back — which
		// for the querySelectorByText path is the page's own text. p.Message is
		// dropped for the same reason and for a second one: it comes from
		// chrome.runtime.lastError, which can carry the tab's URL. See errCode.
		rec.ErrCode = errCode(p.Error)
		// Two of the codes are not failures at all. A command that timed
		// out may well have taken effect — the batch's budget ran out, not
		// the site — and a command that never started was never dispatched.
		switch rec.ErrCode {
		case core.BatchTimeoutCode:
			rec.Outcome = OutcomeTimeout
		case core.BatchNotStartedCode:
			rec.Outcome = OutcomeSkipped
		}
	}

	// The response record carries the command's host and arguments. Without
	// them only `navigate` can ever say anything about a site — because a
	// click or a get_text names no site — so the commonest MCP flow (switch to
	// an open tab, then work) would produce nothing at all.
	rec.Args = m.takeInflight(envelopeID)

	if p.Status == "error" {
		m.enqueueTrace(rec)
		return
	}

	// Payload magnitude on every result, not only the ones past the soft limit:
	// the threshold is the only consumer that matters, but a size that is
	// recorded only when it trips a threshold is a size you cannot reason about
	// after the fact.
	rec.ResultSz = len(p.Data)
	// Content size, for the reads whose result *is* content.
	rec.ContentSz = contentSize(command, p.Data)

	// Soft failure: a read that "succeeded" by returning most of a page is the
	// ADR-0003 incident, and no-error-means-success would otherwise record it as
	// a good procedure.
	//
	// Measured on ContentSz, not ResultSz, and each half of that matters.
	//
	// ResultSz is len(p.Data) — JSON *bytes*. The threshold's own doc and the
	// message below both speak in characters, so a payload of 30,000 CJK
	// characters is 90,011 bytes and was recorded as an oversized read at well
	// under the 60,000-character intent. contentSize already counts runes,
	// which is what the constant was always about.
	//
	// And the gate applied to *every* command, not the reads it describes. A
	// screenshot's base64 data URL is always past 60KB, so every screenshot was
	// recorded as oversized_result. contentSize is 0 for anything that is not
	// a content read, which is exactly the scoping wanted.
	if n := rec.ContentSz; n > SoftFailureThreshold {
		rec.Outcome = OutcomeSoft
		rec.ErrCode = "oversized_result"
		rec.ErrMsg = fmt.Sprintf("read returned %d chars, past the %d soft limit — whole page, not content", n, SoftFailureThreshold)
	}

	if command == "snapshot" {
		if digest := digestOf(p.Data); digest != nil {
			rec.Page = digest
			// The page is the most direct evidence of where it is, and it is the
			// only source that cannot be stale.
			//
			// The router's host comes from a landing command, and a click is not
			// one — so a link that navigates leaves the router naming the site
			// the agent just left. Recording the digest under that host would
			// file a page under a site it was not on, and the page's own URL is
			// the better witness.
			//
			// The router's view is *not* rewritten here: the control plane owns
			// where a tab is, and the next landing or host report corrects it.
			if pageHost := HostFromURL(digest.URL); pageHost != "" {
				host = pageHost
				rec.Host = host
			}
		}
	}

	m.enqueueTrace(rec)
}

// takeInflight returns the args recorded for a command, and forgets them.
func (m *Manager) takeInflight(envelopeID string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.inflight[envelopeID]
	if !ok {
		return nil
	}
	delete(m.inflight, envelopeID)
	// A copy, because a Go map is a reference and this one is already aliased:
	// redactArgs built it, RecordCommand put the same object in the table, and
	// the caller is about to hand it to a TraceRecord. Returning it directly
	// means the record and the table entry are one object, so any later write
	// through rec.Args edits the other.
	//
	// Nothing writes to it today, which is exactly why this reads as harmless
	// — the kind of thing that survives review and then a future "reduce it
	// again to be safe" line edits a shared map in place. Cloning costs one
	// small map per command and makes the record own its data.
	return maps.Clone(in.args)
}

// digestOf reduces a snapshot result to structure (ADR-0018). Returns nil for
// anything that is not a usable snapshot, which is the common case for every
// other command.
func digestOf(data json.RawMessage) *PageDigest {
	if len(data) == 0 {
		return nil
	}
	var res snapshotResult
	if err := json.Unmarshal(data, &res); err != nil || res.Snapshot == "" {
		return nil
	}
	url, title := splitPageLine(res.Snapshot)
	return ParseSnapshot(res.Snapshot, res, url, title)
}

// contentSize measures the characters of content a read returned, and returns 0
// for anything that is not a content read.
//
// Returning 0 rather than a payload length is the whole point. A single
// magnitude cannot serve both questions the trace needs answered: "did this read
// return too much to be content" (a payload question — ResultSz answers it) and
// "is this container on the page worth reading" (a content question). Answering
// the second with the first is not an approximation, it is a category error —
// and it is loudest exactly where it hurts, because a screenshot is the one
// result whose payload is orders of magnitude larger than the text it came from.
//
// The command is checked rather than the payload shape, so a future command that
// returns content under a new key has to be added here deliberately rather than
// starting to rank by accident.
func contentSize(command string, data json.RawMessage) int {
	field := ""
	switch command {
	case "gettext":
		field = "text"
	case "gethtml":
		field = "html"
	default:
		return 0
	}
	var res map[string]json.RawMessage
	if err := json.Unmarshal(data, &res); err != nil {
		return 0
	}
	raw, ok := res[field]
	if !ok {
		return 0
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0
	}
	return utf8.RuneCountInString(s)
}

// splitPageLine reads the `Page: <title> | <url>` prefix the snapshot renderer
// puts on the first line (SnapshotMeta in packages/shared/src/snapshot.ts).
// The split is from the right because a title can contain " | ".
//
// Both halves are page-controlled, and the loop below has to be bounded on the
// right as carefully as on the left: it reads rest[i+1] to test for the space
// after a separator, so a separator sitting on the last byte walked off the end
// of the slice. This runs on every snapshot, in a WS read-loop goroutine, so a
// page-controlled title could take the whole daemon with it.
func splitPageLine(snapshot string) (url, title string) {
	line := snapshot
	if i := indexByte(snapshot, '\n'); i >= 0 {
		line = snapshot[:i]
	}
	const prefix = "Page: "
	if len(line) <= len(prefix) || line[:len(prefix)] != prefix {
		return "", ""
	}
	rest := line[len(prefix):]
	// The last index a separator can sit at is len(rest)-2, because the
	// candidate is rest[i] and the space that must follow it is rest[i+1].
	for i := len(rest) - 2; i >= 1; i-- {
		if rest[i] == '|' && rest[i-1] == ' ' && rest[i+1] == ' ' {
			return rest[i+2:], rest[:i-1]
		}
	}
	return "", ""
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

// Close drains and stops the trace writer, releases the stream handle, then
// releases the directory's writer lock so a later Manager (a restarted daemon)
// can take it.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.writeMu.Lock()
	if !m.writeClosed {
		m.writeClosed = true
		close(m.writeCh)
	}
	m.writeMu.Unlock()
	if m.writerDone != nil {
		<-m.writerDone
	}
	err := m.stream.Close()
	if rerr := releaseWriterLock(m.lock); err == nil {
		err = rerr
	}
	return err
}

var _ core.MemoryHook = (*Manager)(nil)
var _ core.KnowledgeHook = (*Manager)(nil)
