// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"encoding/json"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// Memory reaches an agent by pull and by nothing else (ADR-0064). What rides
// a tool result is the learning plumbing — an operation id, whether the read
// could be remembered, why, and the prompt that asks — and, on a landing, one
// pointer saying this host has learned read strategies and here is how to
// pull them.
//
// What must not ride it is a claim about the site. A snapshot returns
// observation; a stored claim about a page is not an observation of it, and an
// agent reading both would not be able to tell them apart.

// pointerResponse is a landing result carrying the memory pointer, which is
// what the router attaches when the landed host has learned strategies.
func pointerResponse(host string, strategies int, guide bool) core.ResponsePayload {
	return core.ResponsePayload{
		Status:  "ok",
		Message: "Navigated",
		Learning: &core.LearningInfo{Memory: &core.MemoryPointer{
			Host:       host,
			Strategies: strategies,
			Pull:       "memory_show(host=\"" + host + "\")",
			Guide:      guide,
		}},
	}
}

// The landing carries the pointer: this host has learned something, and here
// is how to pull it. It rides the result of the call that landed.
func TestTheLandingCarriesTheMemoryPointer(t *testing.T) {
	router := &fakeRouter{script: func(c capturedCommand) (core.ResponsePayload, bool) {
		return pointerResponse("shop.test", 2, false), true
	}}
	session := newTestClient(t, newTestServer(router, []core.BrowserConnection{onlineBrowser("b-1")}))

	text := resultText(t, callTool(t, session, "navigate", map[string]any{
		"url": "https://shop.test/cart", "tab_id": 1,
	}))

	if !strings.Contains(text, "shop.test has 2 learned read strategies") {
		t.Fatalf("the landing does not carry the memory pointer:\n%s", text)
	}
	if !strings.Contains(text, "memory_show(host=\"shop.test\")") {
		t.Errorf("the pointer does not say how to pull:\n%s", text)
	}
	// The pointer is an addition to the tool's own output, never a
	// replacement for it.
	if !strings.Contains(text, "Navigated") {
		t.Errorf("the tool's own message was lost:\n%s", text)
	}
	if strings.Index(text, "Navigated") > strings.Index(text, "memory:") {
		t.Error("the pointer was placed before the tool's own output; it must come after")
	}
}

// The pointer rides every landing: navigate, tab:new, go_back, go_forward,
// refresh, tab_switch and wait_navigation all answer with the url that
// resulted, and all of them are landings an agent can arrive at.
func TestThePointerRidesEveryLanding(t *testing.T) {
	cases := []struct {
		tool string
		args map[string]any
	}{
		{"navigate", map[string]any{"url": "https://shop.test/", "tab_id": 1}},
		{"tab_new", map[string]any{"url": "https://shop.test/"}},
		{"go_back", map[string]any{"tab_id": 1}},
		{"go_forward", map[string]any{"tab_id": 1}},
		{"refresh", map[string]any{"tab_id": 1}},
		{"tab_switch", map[string]any{"tab_id": 2}},
		{"wait_navigation", map[string]any{"tab_id": 1}},
	}
	for _, c := range cases {
		t.Run(c.tool, func(t *testing.T) {
			router := &fakeRouter{script: func(capturedCommand) (core.ResponsePayload, bool) {
				return pointerResponse("shop.test", 1, false), true
			}}
			session := newTestClient(t, newTestServer(router, []core.BrowserConnection{onlineBrowser("b-1")}))

			text := resultText(t, callTool(t, session, c.tool, c.args))

			if !strings.Contains(text, "shop.test has 1 learned read strategies") {
				t.Errorf("%s does not carry the memory pointer:\n%s", c.tool, text)
			}
		})
	}
}

// The pointer is a pointer: it names the host, counts the strategies and
// names the pull. It never carries a strategy — a landing that handed one
// over would be handing a claim about the site over inside a result the agent
// was about to trust as an observation.
func TestTheMemoryPointerNeverCarriesAStrategy(t *testing.T) {
	raw, err := json.Marshal(core.MemoryPointer{
		Host:       "shop.test",
		Strategies: 2,
		Pull:       "memory_show(host=\"shop.test\")",
	})
	if err != nil {
		t.Fatal(err)
	}
	var pointer map[string]any
	if unmarshalErr := json.Unmarshal(raw, &pointer); unmarshalErr != nil {
		t.Fatal(unmarshalErr)
	}
	for key := range pointer {
		switch key {
		case "host", "strategies", "pull", "guide":
		default:
			t.Errorf("the pointer carries %q; it carries the host, the count and the pull only", key)
		}
	}
	if _, ok := pointer["strategies"]; !ok {
		t.Error("the pointer does not say how many strategies the host has")
	}

	// The learning info the pointer rides in carries the plumbing and the
	// pointer, and nothing else.
	info, err := json.Marshal(core.LearningInfo{
		OperationID: "op_1",
		Eligibility: core.EligibilityCandidate,
		Reason:      "structural_css",
		Opportunity: "This read can be saved as a reusable strategy.",
	})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(info, &fields); err != nil {
		t.Fatal(err)
	}
	for key := range fields {
		switch key {
		case "operationId", "learningEligibility", "learningReason", "learningOpportunity", "memory":
		default:
			t.Errorf("the learning info carries %q; it carries plumbing and the pointer only", key)
		}
	}
}

// The learning plumbing rides the result: an operation id, whether the read
// could be remembered, why, and the prompt that asks. It says "this read can
// be remembered" and carries no claim about the site.
func TestTheLearningPlumbingRidesOnTheResult(t *testing.T) {
	router := &fakeRouter{script: func(c capturedCommand) (core.ResponsePayload, bool) {
		return core.ResponsePayload{Status: "ok", Learning: &core.LearningInfo{
			OperationID: "op_1",
			Eligibility: core.EligibilityCandidate,
			Reason:      "structural_css",
			Opportunity: "This read can be saved as a reusable strategy.",
		}}, true
	}}
	session := newTestClient(t, newTestServer(router, []core.BrowserConnection{onlineBrowser("b-1")}))

	text := resultText(t, callTool(t, session, "snapshot", map[string]any{"tab_id": 1}))

	for _, want := range []string{
		"operation_id: op_1",
		"learning_eligibility: candidate (structural_css)",
		"This read can be saved as a reusable strategy.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the learning plumbing is missing %q:\n%s", want, text)
		}
	}
}

// A snapshot returns observation and nothing else (ADR-0064): the tree, the
// refs, the document id and the stats. No site map, no failure lessons, no
// working sequences, no recommendations, no guide pointer, no stale notice.
func TestASnapshotReturnsObservationAndNoSiteKnowledge(t *testing.T) {
	router := &fakeRouter{script: func(c capturedCommand) (core.ResponsePayload, bool) {
		data, _ := json.Marshal(map[string]any{
			"snapshot":      "Page: T | https://news.example.com/\nlink [World] href=\"/w\" @e1",
			"truncated":     false,
			"nodes_total":   4,
			"nodes_emitted": 2,
			"tier":          0,
		})
		return core.ResponsePayload{Status: "ok", Data: data}, true
	}}
	session := newTestClient(t, newTestServer(router, []core.BrowserConnection{onlineBrowser("b-1")}))

	text := resultText(t, callTool(t, session, "snapshot", map[string]any{"tab_id": 1}))

	// The observation itself — the whole point of the call — survives.
	if !strings.Contains(text, "link [World]") {
		t.Errorf("the snapshot tree was lost:\n%s", text)
	}
	if !strings.Contains(text, "[2/4 nodes") {
		t.Errorf("the snapshot stats line was lost:\n%s", text)
	}
	// The site knowledge that used to ride here is gone, and none of its
	// markers may come back.
	for _, gone := range []string{
		"learned site patterns",
		"Observed to fail here",
		"Sequences that worked here",
		"Resolved offline",
		"checked against this page",
		"no card for",
	} {
		if strings.Contains(text, gone) {
			t.Errorf("the snapshot carries site knowledge (%q):\n%s", gone, text)
		}
	}
}

// A failed call is a failure, and the learning plumbing that rides it says
// nothing about the site either.
func TestAFailedCallCarriesNoSiteKnowledge(t *testing.T) {
	router := &fakeRouter{script: func(c capturedCommand) (core.ResponsePayload, bool) {
		return core.ResponsePayload{
			Status:  "error",
			Error:   "selector_not_found",
			Message: "no match",
			Learning: &core.LearningInfo{
				OperationID: "op_2",
				Eligibility: core.EligibilityNone,
				Reason:      "read_failed",
			},
		}, true
	}}
	session := newTestClient(t, newTestServer(router, []core.BrowserConnection{onlineBrowser("b-1")}))

	result := callTool(t, session, "get_text", map[string]any{"selector": ".nope", "tab_id": 1})
	text := resultText(t, result)
	if !strings.Contains(text, "no match") {
		t.Errorf("the failure was lost:\n%s", text)
	}
	for _, gone := range []string{"learned site patterns", "Observed to fail here", "Sequences that worked here"} {
		if strings.Contains(text, gone) {
			t.Errorf("a failed call carries site knowledge (%q):\n%s", gone, text)
		}
	}
}

// A result with nothing learned on it must read exactly as the tool's own
// output — an install that never learns behaves identically to one that does.
func TestAResultWithoutLearningIsUnchanged(t *testing.T) {
	router := &fakeRouter{script: func(c capturedCommand) (core.ResponsePayload, bool) {
		return core.ResponsePayload{Status: "ok", Message: "Navigated to https://x.test/"}, true
	}}
	session := newTestClient(t, newTestServer(router, []core.BrowserConnection{onlineBrowser("b-1")}))

	text := resultText(t, callTool(t, session, "navigate", map[string]any{
		"url": "https://x.test/", "tab_id": 1,
	}))
	if text != "Navigated to https://x.test/" {
		t.Errorf("output changed with nothing learned on the result: %q", text)
	}
}
