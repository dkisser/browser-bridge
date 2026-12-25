// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

import (
	"encoding/json"
	"strings"
	"testing"
)

// pointerHook is a memory hook that hands back a memory pointer and records
// what it was asked.
type pointerHook struct {
	hostHook
	pointer    *MemoryPointer
	gotCommand string
	gotHost    string
	gotTab     int
	reads      int
}

func (h *pointerHook) MemoryRequest(CommandPayload) (any, error) { return nil, nil }

func (h *pointerHook) ResolveRead(*CommandPayload) error { return nil }

func (h *pointerHook) FinishRead(CommandPayload, Observation, ResponsePayload) *LearningInfo {
	h.reads++
	return &LearningInfo{OperationID: "op_1", Eligibility: EligibilityCandidate, Reason: "structural_css"}
}

func (h *pointerHook) LandingPointer(command, host string, tabID int) *MemoryPointer {
	h.gotCommand, h.gotHost, h.gotTab = command, host, tabID
	return h.pointer
}

// A landing carries the memory pointer and nothing else.
//
// The pointer is one fixed shape: this host has learned read strategies, and
// here is how to pull them. It never carries the strategies themselves — a
// landing that handed them over would be handing a claim about the site over
// inside a result the agent was about to trust as an observation (ADR-0064).
func TestALandingCarriesTheMemoryPointerAndNothingElse(t *testing.T) {
	h := &pointerHook{pointer: &MemoryPointer{
		Host:       "mail.example.com",
		Strategies: 2,
		Pull:       "memory_show(host=\"mail.example.com\")",
	}}
	r, _ := makeRouterWithHook(t, h)

	raw, err := json.Marshal(ResponsePayload{Status: "ok", Data: json.RawMessage(`{"url":"https://mail.example.com/inbox"}`)})
	if err != nil {
		t.Fatal(err)
	}
	out := r.withKnowledge(raw, pendingCall{command: "navigate", tabID: 7})

	var p ResponsePayload
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatal(err)
	}
	if p.Learning == nil || p.Learning.Memory == nil {
		t.Fatalf("the landing carried no memory pointer: %+v", p.Learning)
	}
	if p.Learning.Memory.Strategies != 2 || p.Learning.Memory.Host != "mail.example.com" {
		t.Fatalf("pointer = %+v", p.Learning.Memory)
	}
	// The hook was asked about the right thing: the landing's command, the
	// host the landing named, and the tab it landed on.
	if h.gotCommand != "navigate" || h.gotHost != "mail.example.com" || h.gotTab != 7 {
		t.Fatalf("the hook was asked for %q %q tab %d", h.gotCommand, h.gotHost, h.gotTab)
	}
	// Nothing about a strategy rides on the landing.
	if strings.Contains(string(out), "selector") || strings.Contains(string(out), "purpose") {
		t.Fatalf("the landing carried site knowledge: %s", out)
	}
}

// A landing inside a batch carries the memory pointer too.
//
// The batch's response is the control plane's to finish, so the pointer has to
// be attached there: the batch branch never goes through withKnowledge, and a
// batch that opens a page — the flow the tool description recommends — would
// otherwise land on a known host and say nothing about what it knows
// (ADR-0064).
func TestALandingInsideABatchCarriesTheMemoryPointer(t *testing.T) {
	h := &pointerHook{pointer: &MemoryPointer{
		Host:       "a.test",
		Strategies: 2,
		Pull:       "memory_show(host=\"a.test\")",
	}}
	r, st := makeRouterWithHook(t, h)
	sender := &fakeSender{}

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "navigate", "snapshot"), sender)
	r.HandleBrowserResponse(Envelope{
		ID:        "b1",
		Type:      TypeResponse,
		BrowserID: st.BrowserID(),
		Payload: json.RawMessage(`{"status":"ok","data":{"results":[
			{"index":0,"command":"navigate","tabId":7,"state":"ok","data":{"url":"https://a.test/"}},
			{"index":1,"command":"snapshot","tabId":7,"state":"ok","data":{"snapshot":"a"}}
		]}}`),
	})

	msgs := sender.sentMessages()
	if len(msgs) == 0 {
		t.Fatal("the batch was never answered")
	}
	payload := decodePayload(t, msgs[len(msgs)-1])
	if payload.Learning == nil || payload.Learning.Memory == nil {
		t.Fatalf("the batch's landing carried no memory pointer: %+v", payload.Learning)
	}
	if payload.Learning.Memory.Host != "a.test" {
		t.Errorf("pointer = %+v, want the host the landing named", payload.Learning.Memory)
	}
	// The hook was asked about the landing member, and about the host that
	// member left the tab on.
	if h.gotCommand != "navigate" || h.gotHost != "a.test" {
		t.Errorf("the hook was asked for %q %q", h.gotCommand, h.gotHost)
	}
}

// A batch that failed announces nothing.
//
// The same rule a single landing follows: a failure says why it failed, and
// nothing else. A pointer on a failed batch would be an announcement about a
// page the agent never reached.
func TestAFailedBatchCarriesNoMemoryPointer(t *testing.T) {
	h := &pointerHook{pointer: &MemoryPointer{
		Host:       "a.test",
		Strategies: 2,
		Pull:       "memory_show(host=\"a.test\")",
	}}
	r, st := makeRouterWithHook(t, h)
	sender := &fakeSender{}

	r.HandleInboundCommand(batchEnvelope("b1", st.BrowserID(), "navigate"), sender)
	r.HandleBrowserResponse(Envelope{
		ID:        "b1",
		Type:      TypeResponse,
		BrowserID: st.BrowserID(),
		// A batch that failed after a member had already landed: the member
		// is in the result, and the batch as a whole is a failure.
		Payload: json.RawMessage(`{"status":"error","error":"batch_failed","message":"one member failed","data":{"results":[
			{"index":0,"command":"navigate","tabId":7,"state":"ok","data":{"url":"https://a.test/"}}
		]}}`),
	})

	msgs := sender.sentMessages()
	if len(msgs) == 0 {
		t.Fatal("the batch was never answered")
	}
	payload := decodePayload(t, msgs[len(msgs)-1])
	if payload.Learning != nil && payload.Learning.Memory != nil {
		t.Fatalf("a failed batch announced a memory pointer: %+v", payload.Learning.Memory)
	}
}

// A read carries the learning plumbing and no site knowledge.
//
// The plumbing says "this read can be remembered"; it says nothing about the
// site. A snapshot returns observation, and what the control plane believes
// about the site is pulled, never pushed (ADR-0064).
func TestAReadCarriesNoSiteKnowledge(t *testing.T) {
	h := &pointerHook{pointer: &MemoryPointer{Host: "mail.example.com", Strategies: 2, Pull: "memory_show(host=\"mail.example.com\")"}}
	r, _ := makeRouterWithHook(t, h)

	cmd := CommandPayload{Command: "gettext", TabID: 7, Params: map[string]any{"selector": "tr.zA"}}
	raw, err := json.Marshal(ResponsePayload{Status: "ok", Data: json.RawMessage(`{"text":"hello"}`)})
	if err != nil {
		t.Fatal(err)
	}
	out := r.withKnowledge(raw, pendingCall{command: "gettext", tabID: 7, read: &cmd})

	var p ResponsePayload
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatal(err)
	}
	if p.Learning == nil {
		t.Fatal("the read carried no learning plumbing")
	}
	if p.Learning.OperationID != "op_1" {
		t.Fatalf("learning = %+v", p.Learning)
	}
	if p.Learning.Memory != nil {
		t.Fatalf("a read carried a memory pointer: %+v", p.Learning.Memory)
	}
	// The landing pointer was never asked for: a read is not a landing.
	if h.reads != 1 {
		t.Fatalf("the hook saw %d reads, want 1", h.reads)
	}
	if h.gotCommand != "" {
		t.Fatalf("a read asked for a landing pointer: %q", h.gotCommand)
	}
}
