// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// The admission rules (ADR-0063) are unchanged by ADR-0064: a selector and a
// purpose are checked the same way, and the reason codes are the same. These
// two tables are the contract; the rest of this file checks that the same
// decision is enforced on both sides of the loop — the read that says
// "learnable" and the feedback that creates the strategy.

func TestStructuralSelectorAdmission(t *testing.T) {
	cases := []struct {
		sel, want string
	}{
		{"tr.zA", ""},
		{".sender.name", ""},
		{`tr[role="row"]`, ""},
		{`tr[role=row]`, ""},
		{`tr[role='gridcell']`, ""},
		{`div[role="listitem"]`, ""},
		{`tr.zA[role="row"]`, ""},
		{`tr:has([role="checkbox"])`, ""},
		{"h1.title", ""},
		{"[data-thread-id]", "non_structural_selector"},
		{"tr:has([data-thread-id])", "non_structural_selector"},
		{`tr[data-thread-id="synthetic-thread-1"]`, "attribute_value"},
		{`tr[role="synthetic-thread-1"]`, "attribute_value"},
		{`tr[aria-label="Inbox"]`, "attribute_value"},
		{`input[value="card"]`, "attribute_value"},
		{"[data-id=private]", "attribute_value"},
		{"#thread-1", "id_selector"},
		{"@e1", "ref_selector"},
		{"tr", "bare_tag"},
		{"div > p", "non_structural_selector"},
		{"tr:nth-child(2)", "non_structural_selector"},
		{"tr, td", "non_structural_selector"},
		{"secret message", "non_structural_selector"},
		{"", "selector_required"},
		{"." + strings.Repeat("a", 130), "selector_too_long"},
	}
	for _, tc := range cases {
		if got := structuralSelector(tc.sel); got != tc.want {
			t.Errorf("structuralSelector(%q) = %q, want %q", tc.sel, got, tc.want)
		}
	}
}

func TestPurposeAdmission(t *testing.T) {
	cases := []struct {
		purpose, want string
	}{
		{"Read first conversation", ""},
		{"Read the first email's subject.", ""},
		{"Read first 3 emails", ""},
		{"读取前 3 封邮件。", ""},
		{"读取第一封邮件（含发件人、主题）", ""},
		{"Read 2026-12-21 inbox", ""},
		{"Check unread? Yes!", ""},
		{"sender, subject: time / date", ""},
		{"  Trimmed purpose.  ", ""},
		{"", "missing"},
		{"   ", "missing"},
		{strings.Repeat("a", 65), "too_long"},
		{"Read alice@example.com", "disallowed_characters"},
		{"Read issue #42", "disallowed_characters"},
		{"<b>Read</b>", "disallowed_characters"},
		{"Read [role=row]", "disallowed_characters"},
		{"line1\nline2", "disallowed_characters"},
		{"https://example.com/mail", "disallowed_characters"},
		{"12345", "no_letters"},
		{"...", "no_letters"},
		{"Read thread 18f2a9c", "identifier_like"},
		{"Read order ORD12345", "identifier_like"},
		{"Read message 123456789", "identifier_like"},
	}
	for _, tc := range cases {
		if got := purposeIssue(tc.purpose); got != tc.want {
			t.Errorf("purposeIssue(%q) = %q, want %q", tc.purpose, got, tc.want)
		}
	}
}

func TestFinishReadEligibilityMatchesFeedback(t *testing.T) {
	obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001", Matched: true}
	// The extension reports matched=false for a ref selector: a ref is not
	// CSS, so it cannot be compared with querySelector (content.ts).
	refObs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001"}
	okResp := core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"html":"row"}`)}
	cases := []struct {
		name        string
		tab         int
		cmd         core.CommandPayload
		obs         core.Observation
		resp        core.ResponsePayload
		eligibility string
		reason      string
	}{
		{
			name: "compliant without prompt on fresh tab", tab: 1,
			cmd: core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{"selector": "tr.zA"}},
			obs: obs, resp: okResp, eligibility: core.EligibilityCandidate, reason: "structural_css",
		},
		{
			name: "standard role attribute selector", tab: 2,
			cmd: core.CommandPayload{Command: "gethtml", TabID: 2, Params: map[string]any{"selector": `tr[role="row"]`}},
			obs: obs, resp: okResp, eligibility: core.EligibilityCandidate, reason: "structural_css",
		},
		{
			name: "whole page snapshot", tab: 3,
			cmd: core.CommandPayload{Command: "snapshot", TabID: 3, Params: map[string]any{"filter": "full"}},
			obs: obs, resp: okResp, eligibility: core.EligibilityNone, reason: "whole_page",
		},
		{
			name: "business attribute value", tab: 4,
			cmd: core.CommandPayload{Command: "gethtml", TabID: 4, Params: map[string]any{"selector": `tr[data-thread-id="synthetic-1"]`}},
			obs: obs, resp: okResp, eligibility: core.EligibilityNone, reason: "attribute_value",
		},
		{
			name: "ref selector", tab: 5,
			cmd: core.CommandPayload{Command: "gettext", TabID: 5, Params: map[string]any{"selector": "@e1"}},
			obs: refObs, resp: okResp, eligibility: core.EligibilityNone, reason: "ref_selector",
		},
		{
			name: "expected guard", tab: 6,
			cmd: core.CommandPayload{Command: "gethtml", TabID: 6, Params: map[string]any{"selector": "tr.zA", "expected": map[string]string{"role": "row"}}},
			obs: obs, resp: okResp, eligibility: core.EligibilityNone, reason: "expected_guard",
		},
		{
			name: "failed read", tab: 7,
			cmd: core.CommandPayload{Command: "gethtml", TabID: 7, Params: map[string]any{"selector": "tr.missing"}},
			obs: obs, resp: core.ResponsePayload{Status: "error", Error: "Element not found: tr.missing"}, eligibility: core.EligibilityNone, reason: "read_failed",
		},
		{
			name: "unattested scope", tab: 8,
			cmd: core.CommandPayload{Command: "gethtml", TabID: 8, Params: map[string]any{"selector": "tr.zA"}},
			obs: core.Observation{URL: "chrome://settings", Matched: true}, resp: okResp, eligibility: core.EligibilityNone, reason: "unsupported_scope",
		},
		{
			name: "no landmarks", tab: 9,
			cmd:  core.CommandPayload{Command: "gethtml", TabID: 9, Params: map[string]any{"selector": "tr.zA"}},
			obs:  core.Observation{URL: "https://mail.example.com/inbox", View: "v1", Document: "d1", Matched: true},
			resp: okResp, eligibility: core.EligibilityNone, reason: "landmarks_required",
		},
	}
	m := newTestManager(t, "browser")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := m.FinishRead(tc.cmd, tc.obs, tc.resp)
			if info == nil || info.Eligibility != tc.eligibility || info.Reason != tc.reason {
				t.Fatalf("FinishRead = %+v, want %s/%s", info, tc.eligibility, tc.reason)
			}
			if info.Opportunity != "" {
				t.Fatalf("unexpected prompt %q", info.Opportunity)
			}
			_, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
				"operationId": info.OperationID, "outcome": "success", "purpose": "Read first row",
			}})
			if tc.eligibility == core.EligibilityCandidate {
				if err != nil {
					t.Fatalf("eligible read rejected by feedback: %v", err)
				}
				return
			}
			var me *core.MemoryError
			if !errors.As(err, &me) || me.Code != "read_not_learnable" || me.Reason != tc.reason {
				t.Fatalf("feedback error = %v, want read_not_learnable/%s", err, tc.reason)
			}
		})
	}
}

func TestFeedbackErrorTaxonomyAndRetry(t *testing.T) {
	m := newTestManager(t, "browser")
	obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001", Matched: true}
	cmd := core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{"selector": `tr[role="row"]`}}
	feedback := func(id string, params map[string]any) (feedbackResult, *core.MemoryError) {
		t.Helper()
		params["operationId"] = id
		raw, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: params})
		var memoryErr *core.MemoryError
		if errors.As(err, &memoryErr) {
			return feedbackResult{}, memoryErr
		}
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		res, ok := raw.(feedbackResult)
		if !ok {
			t.Fatalf("unexpected result %T", raw)
		}
		return res, nil
	}

	if _, me := feedback("op_missing", map[string]any{"outcome": "success", "purpose": "Read first row"}); me == nil || me.Code != "unknown_operation" {
		t.Fatalf("unknown operation = %+v", me)
	}

	info := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
	if _, me := feedback(info.OperationID, map[string]any{"outcome": "success"}); me == nil || me.Code != "purpose_required" {
		t.Fatalf("missing purpose = %+v", me)
	}
	for _, bad := range []string{"Read alice@example.com", "Read thread 18f2a9c", strings.Repeat("a", 65)} {
		if _, memErr := feedback(info.OperationID, map[string]any{"outcome": "success", "purpose": bad}); memErr == nil || memErr.Code != "invalid_purpose" {
			t.Fatalf("invalid purpose %q = %+v", bad, memErr)
		}
	}
	if _, ok := m.Store().Get("mail.example.com"); ok {
		t.Fatal("failed purpose validation wrote a card")
	}

	created, me := feedback(info.OperationID, map[string]any{"outcome": "success", "purpose": "Read the first email's subject."})
	if me != nil || created.Status != KnowledgeCandidate {
		t.Fatalf("retry after purpose fix = %+v, %v", created, me)
	}
	rev := created
	again, me := feedback(info.OperationID, map[string]any{"outcome": "success", "purpose": "Read the first email's subject."})
	if me != nil || again != rev {
		t.Fatal("duplicate feedback was not idempotent")
	}
	card, _ := m.Store().Get("mail.example.com")
	if len(card.Knowledge) != 1 || card.Revision != 1 {
		t.Fatalf("retry duplicated writes: %+v", card)
	}

	// Whole-page snapshot is told apart from both purpose and operation errors.
	full := m.FinishRead(core.CommandPayload{Command: "snapshot", TabID: 1, Params: map[string]any{"filter": "full"}}, obs, core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"snapshot":"tree"}`)})
	if _, memErr := feedback(full.OperationID, map[string]any{"outcome": "success", "purpose": "Read first row"}); memErr == nil || memErr.Code != "read_not_learnable" || memErr.Reason != "whole_page" {
		t.Fatalf("whole page = %+v", memErr)
	}

	// An expired lease reports unknown_operation rather than read_not_learnable.
	expired := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
	m.live.operations[expired.OperationID].expires = 0
	if _, memErr := feedback(expired.OperationID, map[string]any{"outcome": "success", "purpose": "Read first row"}); memErr == nil || memErr.Code != "unknown_operation" {
		t.Fatalf("expired operation = %+v", memErr)
	}

	// An outcome outside the closed set is refused before anything is written.
	// It needs an operation of its own: an operation that has already been
	// answered replays its answer instead.
	fresh := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
	if _, memErr := feedback(fresh.OperationID, map[string]any{"outcome": "maybe", "purpose": "Read the first email's subject."}); memErr == nil || memErr.Code != "unsupported_outcome" {
		t.Fatalf("unsupported outcome = %+v", memErr)
	}

	// The recall path (ADR-0064): a pull hands out the strategy, the recall
	// id executes it, and the validation never creates a second candidate.
	obs.Document = "d2"
	m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
	search, err := m.MemoryRequest(core.CommandPayload{Command: "memory:search", TabID: 1, Params: map[string]any{
		"host": "mail.example.com", "url": "https://mail.example.com/",
	}})
	if err != nil {
		t.Fatal(err)
	}
	pull, ok := search.(PullResult)
	if !ok {
		t.Fatalf("unexpected search result %T", search)
	}
	if len(pull.Strategies) != 1 || pull.Strategies[0].RecallID == "" {
		t.Fatalf("strategies = %+v", pull.Strategies)
	}
	recallCmd := core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{"recallId": pull.Strategies[0].RecallID}}
	if err := m.ResolveRead(&recallCmd); err != nil {
		t.Fatal(err)
	}
	recInfo := m.FinishRead(recallCmd, obs, core.ResponsePayload{Status: "ok"})
	if recInfo.Eligibility != core.EligibilityRecallOnly || recInfo.Reason != "recall" {
		t.Fatalf("recall eligibility = %+v", recInfo)
	}
	// The purpose is optional when a strategy is being validated rather than
	// created: there is nothing new to name.
	validated, me := feedback(recInfo.OperationID, map[string]any{"outcome": "success"})
	if me != nil || validated.Status != KnowledgeVerified {
		t.Fatalf("recall validation = %+v, %v", validated, me)
	}
	card, _ = m.Store().Get("mail.example.com")
	if len(card.Knowledge) != 1 {
		t.Fatal("recall feedback created a new candidate")
	}
}
