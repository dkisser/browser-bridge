// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// The helpers in this file are shared by the other test files in the package,
// so they live here: a Manager over a fresh directory, a card on disk that
// stands in for a learner that has already run, and the two small payload
// builders the trace tests use.
//
// ADR-0064 changed what a card holds — the site map, the failure lessons and
// the working sequences are gone, and a card now holds read strategies scoped
// to a page view (SiteCard.Knowledge) — so seedCard builds that.

func newTestManager(t *testing.T, browserID string) *Manager {
	t.Helper()
	m, err := New(Options{DataDir: t.TempDir(), BrowserID: browserID})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// seedCard puts a card on disk directly, standing in for a learner that has
// already run. The card holds one usable read strategy for the host's root
// page view, which is what the pull path serves.
func seedCard(t *testing.T, m *Manager, host string) *SiteCard { //nolint:unparam // varied per test as coverage grows
	t.Helper()
	card := &SiteCard{
		Host:     host,
		Revision: 1,
		Identity: ViewIdentity,
		Knowledge: []KnowledgeEntry{{
			ID:            "k_" + core.NewID(),
			Version:       1,
			Status:        KnowledgeVerified,
			Purpose:       "Read the first conversation",
			Strategy:      ReadStrategy{Command: "gettext", Params: ReadParams{Selector: "tr.zA"}},
			Applicability: KnowledgeScope{Page: ViewDigest(host, "/"), Landmarks: "10001"},
		}},
	}
	if err := m.Store().Put(card); err != nil {
		t.Fatalf("seed card: %v", err)
	}
	return card
}

func okPayload(data string) core.ResponsePayload {
	return core.ResponsePayload{Status: "ok", Data: json.RawMessage(data)}
}

// recordNavigate drives the hook exactly as the router does for a landing: the
// router resolves the host from the landing result and tells the store.
func recordNavigate(t *testing.T, m *Manager, env, url string, tab int) { //nolint:unparam // varied per test as coverage grows
	t.Helper()
	host := Host(url)
	m.RecordCommand(env, "navigate", host, tab, map[string]any{"url": url})
	m.RecordResult(env, "navigate", host, tab, okPayload(`{"url":"`+url+`","title":"Example News"}`))
	m.RecordCommand(env, "snapshot", host, tab, nil)
	m.RecordResult(env, "snapshot", host, tab, okPayload(snapshotJSON(testSnapshot)))
}

func snapshotJSON(text string) string {
	lines := strings.Split(text, "\n")
	return `{"snapshot":` + mustJSON(strings.Join(lines, "\n")) +
		`,"truncated":false,"nodes_total":8,"nodes_emitted":6,"tier":0}`
}

func mustJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestOversizedResultIsRecordedAsAFailure(t *testing.T) {
	m := newTestManager(t, "b-1")
	recordNavigate(t, m, "e1", "https://news.example.com/", 1)

	big := strings.Repeat("x", SoftFailureThreshold+1)
	m.RecordCommand("e2", "gethtml", "news.example.com", 1, map[string]any{"selector": "body"})
	m.RecordResult("e2", "gethtml", "news.example.com", 1, core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"html":"` + big + `"}`)})

	recs, _, _, err := m.Stream().ReadFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range recs {
		if r.Command == "gethtml" && r.Outcome == OutcomeSoft {
			found = true
			if r.ErrCode != "oversized_result" {
				t.Errorf("soft failure code = %q", r.ErrCode)
			}
		}
	}
	if !found {
		t.Error("a read past the soft limit was not recorded as a soft failure")
	}
}

func TestTypedInputNeverReachesTheStream(t *testing.T) {
	m := newTestManager(t, "b-1")
	recordNavigate(t, m, "e1", "https://news.example.com/", 1)
	m.RecordCommand("e2", "type", "news.example.com", 1, map[string]any{"selector": "#q", "text": "hunter2", "submit": true})
	m.RecordResult("e2", "type", "news.example.com", 1, okPayload(`{"typed":"#q"}`))

	recs, _, _, err := m.Stream().ReadFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Kind != KindCommand || r.Command != "type" {
			continue
		}
		if _, ok := r.Args["text"]; ok {
			t.Error("the typed text was written to the stream")
		}
		if r.Args["selector"] != "#q" {
			t.Errorf("selector = %v, want it kept — it is structure, not content", r.Args["selector"])
		}
	}
}

// A landing on a page that names no host has nothing to point at.
//
// The card injection this used to be about is gone (ADR-0064), so what is
// under test now is the memory pointer: it is keyed on the host the landing
// resolved to, and a page that names no host resolves to none.
func TestANonSiteLandingCarriesNoMemoryPointer(t *testing.T) {
	m := newTestManager(t, "b-1")
	seedCard(t, m, "news.example.com")

	// Written out rather than through recordNavigate, because that helper
	// also snapshots testSnapshot — a news.example.com page. Pairing
	// "navigated to about:blank" with a news snapshot made the old
	// assertion the opposite of what it said.
	m.RecordCommand("e1", "navigate", "", 1, map[string]any{"url": "about:blank"})
	m.RecordResult("e1", "navigate", "", 1, okPayload(`{"url":"about:blank","title":"New Tab"}`))

	if p := m.LandingPointer("navigate", "", 1); p != nil {
		t.Errorf("a landing on about:blank carried a memory pointer: %+v", p)
	}
	// And the host that does have a card still gets its pointer: the lookup
	// is for the host, not for the tab.
	if p := m.LandingPointer("navigate", "news.example.com", 1); p == nil {
		t.Error("the learned host lost its pointer")
	}
}

// A payload the control plane synthesized itself is not a fact about the site
// the tab happens to be on, so it is recorded under its own kind and never as
// a response about the page.
func TestARouterErrorIsRecordedAsItsOwnKind(t *testing.T) {
	m := newTestManager(t, "b-1")
	m.RecordRouterError("e1", "gettext", "news.example.com", 1, core.ResponsePayload{Status: "error", Error: "browser_offline"})

	recs, _, _, err := m.Stream().ReadFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	var found *TraceRecord
	for i := range recs {
		if recs[i].Kind == KindRouterError {
			found = &recs[i]
		}
		if recs[i].Kind == KindResponse {
			t.Fatal("a router error was recorded as a response about the page")
		}
	}
	if found == nil {
		t.Fatal("the router error was not recorded")
	}
	if found.Outcome != OutcomeError || found.ErrCode != "browser_offline" {
		t.Fatalf("router error = %+v", found)
	}
}

func TestManagerSatisfiesTheRouterHook(t *testing.T) {
	// Compile-time proof that the control plane's interface and the store agree.
	var _ core.MemoryHook = (*Manager)(nil)
}

// The soft-failure gate has to measure what its own constant describes.
//
// It read len(p.Data) — JSON bytes — while the constant, its doc and the
// recorded message all spoke in characters. Two consequences, both silent:
//
//   - A read in a non-Latin script tripped it far below the intent. 30,000 CJK
//     characters is 90,011 bytes against a 60,000-*character* threshold, so
//     every agent working in CJK or Japanese permanently learned "reads fail
//     here".
//   - It ran on every command, not the reads it is about, so every screenshot
//     was filed as oversized_result. A screenshot's base64 data URL is always
//     past the limit, so no screenshot could ever be recorded as a success.
func TestTheSoftFailureGateMeasuresReadCharacters(t *testing.T) {
	m := newTestManager(t, "b-1")
	recordNavigate(t, m, "e1", "https://news.example.com/", 1)

	// 30,000 CJK characters: three bytes each, so 90KB and well under the
	// 60,000-character intent.
	cjk := strings.Repeat("読", 30_000)
	m.RecordCommand("e2", "gettext", "news.example.com", 1, map[string]any{"selector": "body"})
	m.RecordResult("e2", "gettext", "news.example.com", 1,
		core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"text":"` + cjk + `"}`)})

	// A screenshot is large by construction and is not a page dump.
	m.RecordCommand("e3", "screenshot", "news.example.com", 1, nil)
	m.RecordResult("e3", "screenshot", "news.example.com", 1,
		core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"dataUrl":"data:image/png;base64,` + strings.Repeat("A", 90_000) + `"}`)})

	recs, _, _, err := m.Stream().ReadFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Outcome != OutcomeSoft {
			continue
		}
		t.Errorf("%s was recorded as a soft failure (%s): a %s-sized result is not a page dump",
			r.Command, r.ErrCode, map[string]string{"gettext": "30,000-character", "screenshot": "90KB"}[r.Command])
	}
}

// New must not leak the stream's file handle when a later step fails.
//
// OpenStream holds an append handle for the life of the manager, and the caller
// treats New's error as recoverable: app.go logs "self-learning disabled" and
// brings the control plane up anyway. So a leaked handle is not a transient —
// the daemon lives on with an unclosed append fd, reachable whenever
// data/cards exists as a regular file.
func TestNewReleasesTheStreamWhenALaterOpenFails(t *testing.T) {
	dir := t.TempDir()
	// Make OpenStore fail: the cards path exists, as a regular file.
	if err := os.WriteFile(filepath.Join(dir, "cards"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}

	before := openFDs(t)
	if _, err := New(Options{DataDir: dir, BrowserID: "b"}); err == nil {
		t.Fatal("New succeeded with an unusable cards path")
	}
	after := openFDs(t)
	if after > before {
		t.Errorf("New leaked %d file descriptor(s): %d before, %d after", after-before, before, after)
	}
}

// openFDs counts this process's open file descriptors, or returns 0 where the
// platform does not expose the directory (in which case the assertion above
// is a no-op rather than a false failure).
func openFDs(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		return 0
	}
	return len(entries)
}

// Only one Manager may write a data directory at a time.
//
// The trace stream used to be shared by several processes — the daemon,
// `bridge memory learn`, `bench record` — and each had to be trusted not to
// collide: only the daemon rotated, the cursor was re-read before every pass,
// and the rest was enforced by convention. The writer lock refuses the second
// Manager instead, so the collision has nothing to manage.
func TestASecondManagerOverALiveDirectoryIsRefused(t *testing.T) {
	dir := t.TempDir()
	first, err := New(Options{DataDir: dir, BrowserID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, lockErr := New(Options{DataDir: dir, BrowserID: "c"}); !errors.Is(lockErr, ErrWriterLocked) {
		t.Fatalf("second Manager error = %v, want ErrWriterLocked", lockErr)
	}
	if closeErr := first.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	// Close releases the lock so the next process (a CLI pass after the
	// daemon stopped, the daemon after a restart) can open the directory.
	second, err := New(Options{DataDir: dir, BrowserID: "c"})
	if err != nil {
		t.Fatalf("after Close: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}

// The lone Manager rolls the stream over at startup when it has outgrown its
// ceiling.
//
// There is no learner any more (ADR-0064 stopped the passive one), so nothing
// holds a cursor into the stream and the rotation no longer has to wait for a
// reader to catch up: the readers — `bridge memory history`, `bench record`
// and the audit trail — read the retained generation and the active file
// together.
func TestTheLoneManagerRotatesAtStartup(t *testing.T) {
	dir := t.TempDir()
	// A stream past the ceiling, written by a previous process.
	stream, err := OpenStream(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = stream.Append(TraceRecord{
		Kind: KindCommand, AtMs: 1, Envelope: "e1", Command: "gettext",
		Args: map[string]any{"selector": strings.Repeat("x", streamRotateBytes)},
	}); err != nil {
		t.Fatal(err)
	}
	if err = stream.Close(); err != nil {
		t.Fatal(err)
	}

	m, err := New(Options{DataDir: dir, BrowserID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })

	if _, statErr := os.Stat(filepath.Join(dir, "stream.jsonl.1")); statErr != nil {
		t.Errorf("the stream outgrew its ceiling at startup and was not rotated: %v", statErr)
	}
}

// A snapshot must be filed under the site the page is on, not the one the
// router last saw.
//
// The router's host comes from a landing command, and a click is not one — so
// a link that navigates leaves it naming the site the agent just left. The
// snapshot's own `Page:` line names the site it is actually on, and that is
// the only source that cannot be stale.
func TestASnapshotIsFiledUnderTheSiteItsOwnPageNames(t *testing.T) {
	m := newTestManager(t, "b-1")
	// The tab is known to be on the old site — a landing said so.
	recordNavigate(t, m, "e1", "https://mail.example.com/u/0/", 1)

	// The agent clicks a link and the next snapshot is the new site.
	m.RecordCommand("e2", "snapshot", "mail.example.com", 1, nil)
	m.RecordResult("e2", "snapshot", "mail.example.com", 1, core.ResponsePayload{
		Status: "ok",
		Data:   json.RawMessage(`{"snapshot":"Page: News | https://news.example.com/\nheading @e1\n","nodes_total":1,"nodes_emitted":1}`),
	})

	recs, _, _, err := m.Stream().ReadFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	var snap *TraceRecord
	for i := range recs {
		if recs[i].Command == "snapshot" && recs[i].Page != nil {
			snap = &recs[i]
		}
	}
	if snap == nil {
		t.Fatal("no snapshot record found")
	}
	if snap.Page.URL != "https://news.example.com/" {
		t.Errorf("the digest's own url = %q, want the news site", snap.Page.URL)
	}
	if snap.Host != "news.example.com" {
		t.Errorf("the snapshot is filed under %q; the news page was merged into the mail card", snap.Host)
	}
}

// A trace record must own its args, not share them with the inflight table.
//
// redactArgs builds one map, RecordCommand stores that same object in
// m.inflight, and takeInflight handed the very same object to the caller's
// TraceRecord. Nothing writes to it today — which is why it reads as harmless —
// but the day someone adds a line like
// `rec.Args["selector"] = safeSelector(...)` to "reduce it again to be safe",
// that line edits the table's object too, and it looks like a pure function.
// The project rule is that data is copied rather than shared, so the record
// gets its own.
func TestATraceRecordOwnsItsArgs(t *testing.T) {
	m := newTestManager(t, "b-1")
	m.RecordCommand("e1", "gettext", "news.example.com", 1, map[string]any{"selector": "#entry"})

	// Hold the same map the table holds, by reading it under the lock.
	m.mu.Lock()
	shared := m.inflight["e1"].args
	m.mu.Unlock()

	got := m.takeInflight("e1")
	if got == nil {
		t.Fatal("takeInflight returned nothing")
	}
	if reflect.ValueOf(got).Pointer() == reflect.ValueOf(shared).Pointer() {
		t.Fatal("takeInflight handed back the table's own map, so the record aliases it")
	}

	// Mutating what the caller received must not reach back into the table.
	got["selector"] = "mutated"
	if shared["selector"] == "mutated" {
		t.Error("writing through the returned map changed the inflight table's object")
	}
}
