// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The router's half of the batch contract: what may run, how a batch's
// members reach the trace, and what the caller is answered with.
//
// A batch is one envelope carrying N commands. Everything downstream of the
// router — the trace, the memory hook, the learner — still expects one
// command and one result per envelope id, so the router is where a batch
// has to be taken apart again.

// batchTraceHook is a MemoryHook double that keeps the envelope id of every
// command and result.
//
// The id is the point: the learner pairs a command with its result by id, so
// a batch whose members shared one id would have every member's result
// attributed to the first member.
type batchTraceHook struct {
	mu       sync.Mutex
	commands []string
	results  []string
}

func (h *batchTraceHook) RecordCommand(envelopeID, command, _ string, _ int, _ map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commands = append(h.commands, envelopeID+"|"+command)
}

func (h *batchTraceHook) RecordResult(envelopeID, command, _ string, _ int, payload ResponsePayload) {
	h.mu.Lock()
	defer h.mu.Unlock()
	outcome := payload.Status
	if payload.Error != "" {
		outcome = payload.Error
	}
	h.results = append(h.results, envelopeID+"|"+command+":"+outcome)
}

func (h *batchTraceHook) RecordRouterError(_, _, _ string, _ int, _ ResponsePayload) {}

func (h *batchTraceHook) TakeSiteNote(_, _ string, _ int) string { return "" }

func (h *batchTraceHook) snapshot() (commands, results []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.commands...), append([]string(nil), h.results...)
}

// makeBatchRouter is makeRouterWithHook with the extension online, because
// the batch path is about what reaches the browser and what does not.
func makeBatchRouter(t *testing.T, h MemoryHook) (*Router, *StateManager, *fakeBrowser) {
	t.Helper()
	t.Setenv("BB_HOME", t.TempDir())
	st, err := NewStateManager()
	if err != nil {
		t.Fatalf("NewStateManager: %v", err)
	}
	st.SetStatus(StatusOnline)
	browser := &fakeBrowser{online: true, deliver: true}
	return NewRouter(st, browser, &fakeRegistry{}, log.New(io.Discard, "", 0), WithMemoryHook(h)), st, browser
}

// batchEnvelope is a batch command envelope with the given members.
func batchEnvelope(id, browserID string, members ...string) Envelope {
	parts := make([]string, 0, len(members))
	for _, member := range members {
		parts = append(parts, fmt.Sprintf(`{"command":%q,"tabId":7}`, member))
	}
	payload := fmt.Sprintf(
		`{"command":"batch","tabId":0,"params":{"budgetMs":30000,"commands":[%s]}}`,
		strings.Join(parts, ","))
	return Envelope{
		ID:        id,
		Type:      TypeCommand,
		BrowserID: browserID,
		Payload:   json.RawMessage(payload),
		Timestamp: time.Now().UnixMilli(),
	}
}

// A batch that cannot run is rejected whole, before anything is dispatched
// and before anything is traced: the request is what is wrong, and a
// half-executed batch is worse than one that never started.
func TestRouterRejectsABatchItCannotRun(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		members []string
		want    string
	}{
		{"too many commands", "b1", make([]string, MaxBatchCommands+1), "limit is 20"},
		{"tab:new", "b2", []string{"navigate", "tab:new"}, "tab:new"},
		{"tab:close", "b3", []string{"tab:close"}, "tab:close"},
		{"an id that is not a name", "../escape", []string{"navigate"}, "not a valid identifier"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &batchTraceHook{}
			r, st, browser := makeBatchRouter(t, h)
			sender := &fakeSender{}

			r.HandleInboundCommand(batchEnvelope(tc.id, st.BrowserID(), tc.members...), sender)

			msgs := sender.sentMessages()
			if len(msgs) != 1 {
				t.Fatalf("sender got %d messages, want 1: %v", len(msgs), msgs)
			}
			payload := decodePayload(t, msgs[0])
			if payload.Status != "error" {
				t.Errorf("status = %q, want error", payload.Status)
			}
			if payload.Error != "batch_rejected" {
				t.Errorf("error = %q, want batch_rejected", payload.Error)
			}
			if !strings.Contains(payload.Message, tc.want) {
				t.Errorf("message = %q, want it to mention %q", payload.Message, tc.want)
			}
			if got := browser.sentMessages(); len(got) != 0 {
				t.Errorf("the extension got %v, want nothing: a rejected batch is not dispatched", got)
			}
			commands, results := h.snapshot()
			if len(commands) != 0 || len(results) != 0 {
				t.Errorf("trace = %v / %v, want nothing: a rejected batch is not traced", commands, results)
			}
		})
	}
}

// A rejected batch leaves no route behind: the sender is answered, so the
// route has nothing left to wait for.
func TestRouterDropsTheRouteOfARejectedBatch(t *testing.T) {
	h := &batchTraceHook{}
	r, st, _ := makeBatchRouter(t, h)
	sender := &fakeSender{}

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "tab:new"), sender)

	r.mu.Lock()
	_, stillThere := r.pending["b1"]
	r.mu.Unlock()
	if stillThere {
		t.Error("the rejected batch left its route behind")
	}
}

// One envelope, N command/result pairs.
//
// The trace keys are the batch id and the member's position, so each member
// is a command/result pair to everything that reads the trace — the
// learner's inflight map is untouched by this.
func TestRouterTracesABatchAsOnePairPerMember(t *testing.T) {
	h := &batchTraceHook{}
	r, st, _ := makeBatchRouter(t, h)
	sender := &fakeSender{}

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "navigate", "snapshot", "click"), sender)

	commands, _ := h.snapshot()
	want := []string{"b1#0|navigate", "b1#1|snapshot", "b1#2|click"}
	if len(commands) != len(want) {
		t.Fatalf("traced commands = %v, want %v", commands, want)
	}
	for i, w := range want {
		if commands[i] != w {
			t.Errorf("traced command %d = %q, want %q", i, commands[i], w)
		}
	}

	r.HandleBrowserResponse(Envelope{
		ID:        "b1",
		Type:      TypeResponse,
		BrowserID: st.BrowserID(),
		Payload: json.RawMessage(`{"status":"ok","data":{"results":[
			{"index":0,"command":"navigate","tabId":7,"state":"ok","data":{"url":"https://a.test/"}},
			{"index":1,"command":"snapshot","tabId":7,"state":"ok","data":{"snapshot":"a"}},
			{"index":2,"command":"click","tabId":7,"state":"error","errCode":"batch_timeout","message":"batch timed out"}]}}`),
		Timestamp: time.Now().UnixMilli(),
	})

	_, results := h.snapshot()
	wantResults := []string{
		"b1#0|navigate:ok",
		"b1#1|snapshot:ok",
		"b1#2|click:batch_timeout",
	}
	if len(results) != len(wantResults) {
		t.Fatalf("traced results = %v, want %v", results, wantResults)
	}
	for i, w := range wantResults {
		if results[i] != w {
			t.Errorf("traced result %d = %q, want %q", i, results[i], w)
		}
	}
}

// A command that never started is not a failure: it was never dispatched, so
// nothing about the site was learned from it. The trace says so with its own
// code, and the learner skips it.
func TestRouterTracesANotStartedMemberAsNotStarted(t *testing.T) {
	h := &batchTraceHook{}
	r, st, _ := makeBatchRouter(t, h)
	sender := &fakeSender{}

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "navigate", "snapshot"), sender)
	r.HandleBrowserResponse(Envelope{
		ID:        "b1",
		Type:      TypeResponse,
		BrowserID: st.BrowserID(),
		Payload: json.RawMessage(`{"status":"ok","data":{"results":[
			{"index":0,"command":"navigate","tabId":7,"state":"ok","data":{"url":"https://a.test/"}},
			{"index":1,"command":"snapshot","tabId":7,"state":"not_started"}]}}`),
		Timestamp: time.Now().UnixMilli(),
	})

	_, results := h.snapshot()
	if len(results) != 2 || results[1] != "b1#1|snapshot:not_started" {
		t.Errorf("traced results = %v, want the second member traced as not_started", results)
	}
}

// The counts the caller reads are the control plane's to compute: it is the
// side that turns an oversized result into a stored one, so it is the only
// side that knows which bucket a member ended in.
func TestRouterAnswersWithTheBatchCounts(t *testing.T) {
	h := &batchTraceHook{}
	r, st, _ := makeBatchRouter(t, h)
	sender := &fakeSender{}

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "navigate", "click", "snapshot"), sender)
	r.HandleBrowserResponse(Envelope{
		ID:        "b1",
		Type:      TypeResponse,
		BrowserID: st.BrowserID(),
		Payload: json.RawMessage(`{"status":"ok","data":{"results":[
			{"index":0,"command":"navigate","tabId":7,"state":"ok","data":{"url":"https://a.test/"}},
			{"index":1,"command":"click","tabId":7,"state":"error","errCode":"batch_timeout","message":"batch timed out"},
			{"index":2,"command":"snapshot","tabId":7,"state":"not_started"}]}}`),
		Timestamp: time.Now().UnixMilli(),
	})

	msgs := sender.sentMessages()
	if len(msgs) != 1 {
		t.Fatalf("sender got %d messages, want 1", len(msgs))
	}
	payload := decodePayload(t, msgs[0])
	if payload.Status != "ok" {
		t.Fatalf("status = %q, want ok", payload.Status)
	}
	var data BatchResponseData
	if err := json.Unmarshal(payload.Data, &data); err != nil {
		t.Fatalf("decode batch data: %v", err)
	}
	if data.Completed != 1 || data.TimedOut != 1 || data.NotStarted != 1 {
		t.Errorf("counts = %+v, want one ok, one timed out, one not started", data.BatchSummary)
	}
	total := data.Completed + data.Errored + data.TimedOut + data.NotStarted + data.Stored
	if total != 3 {
		t.Errorf("counts add up to %d, want the 3 members", total)
	}
}

// A result too large to return is written to a file by the control plane and
// reported as stored, with the path and the size. The caller never sees the
// body — that is the point.
func TestRouterStoresAnOversizedBatchResult(t *testing.T) {
	h := &batchTraceHook{}
	r, st, _ := makeBatchRouter(t, h)
	sender := &fakeSender{}
	big := strings.Repeat("x", MaxReadResultChars+1)

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "gethtml"), sender)
	r.HandleBrowserResponse(Envelope{
		ID:        "b1",
		Type:      TypeResponse,
		BrowserID: st.BrowserID(),
		Payload:   json.RawMessage(`{"status":"ok","data":{"results":[{"index":0,"command":"gethtml","tabId":7,"state":"ok","data":"` + big + `"}]}}`),
		Timestamp: time.Now().UnixMilli(),
	})

	msgs := sender.sentMessages()
	if len(msgs) != 1 {
		t.Fatalf("sender got %d messages, want 1", len(msgs))
	}
	payload := decodePayload(t, msgs[0])
	var data BatchResponseData
	if err := json.Unmarshal(payload.Data, &data); err != nil {
		t.Fatalf("decode batch data: %v", err)
	}
	if len(data.Results) != 1 {
		t.Fatalf("results = %d, want 1", len(data.Results))
	}
	stored := data.Results[0]
	if stored.State != BatchStateStored {
		t.Fatalf("state = %q, want %q", stored.State, BatchStateStored)
	}
	if stored.File == "" {
		t.Fatal("the stored result carries no path")
	}
	if stored.Data != nil {
		t.Errorf("the body is still in the response: %d bytes", len(stored.Data))
	}
	want := filepath.Join(st.DataDir(), BatchesDirName, "b1-0.json")
	if stored.File != want {
		t.Errorf("file = %q, want %q", stored.File, want)
	}
	if _, err := os.Stat(stored.File); err != nil {
		t.Errorf("the stored file is not there: %v", err)
	}
	if data.Stored != 1 {
		t.Errorf("stored = %d, want 1", data.Stored)
	}
}

// A response the control plane cannot read is passed through rather than
// swallowed: the caller can see that a batch came back at all.
func TestRouterPassesAnUnreadableBatchResponseThrough(t *testing.T) {
	h := &batchTraceHook{}
	r, st, _ := makeBatchRouter(t, h)
	sender := &fakeSender{}

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "navigate"), sender)
	r.HandleBrowserResponse(Envelope{
		ID:        "b1",
		Type:      TypeResponse,
		BrowserID: st.BrowserID(),
		Payload:   json.RawMessage(`{"status":"ok","data":"not a batch result"}`),
		Timestamp: time.Now().UnixMilli(),
	})

	msgs := sender.sentMessages()
	if len(msgs) != 1 {
		t.Fatalf("sender got %d messages, want 1", len(msgs))
	}
	payload := decodePayload(t, msgs[0])
	if payload.Status != "ok" {
		t.Errorf("status = %q, want ok", payload.Status)
	}
	if string(payload.Data) != `"not a batch result"` {
		t.Errorf("data = %s, want the original payload", payload.Data)
	}
}
