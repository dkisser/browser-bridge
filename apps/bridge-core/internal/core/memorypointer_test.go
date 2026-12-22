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
