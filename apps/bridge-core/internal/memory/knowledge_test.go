// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// The knowledge lifecycle, end to end and through the only path learning has
// (ADR-0064): a read that says it is learnable, an explicit feedback that
// creates the candidate, a pull that hands it out, a recall that executes it,
// and feedback that verifies or retires it.

// A card written before ADR-0064 still parses: its old entries read as empty
// and they disappear the next time the card is written. Nothing here deletes
// user data, and a knowledge entry written now survives a restart.
func TestALegacyCardStillParsesAndItsKnowledgeSurvivesARestart(t *testing.T) {
	m := newTestManager(t, "b-1")
	const host = "mail.example.com"
	legacy := &SiteCard{Host: host, Revision: 3}
	if err := m.Store().Put(legacy); err != nil {
		t.Fatalf("seed legacy card: %v", err)
	}
	raw, err := os.ReadFile(m.Store().Path(host))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "knowledge") {
		t.Fatalf("the legacy card carries a knowledge section: %s", raw)
	}

	reopened, err := OpenStore(m.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := reopened.Read(host)
	if err != nil || c == nil {
		t.Fatalf("reopen: %v", err)
	}
	if c.Revision != 3 || len(c.Knowledge) != 0 {
		t.Fatalf("legacy card = %+v, want revision 3 and no knowledge", c)
	}

	entry := KnowledgeEntry{ID: "k1", Version: 1, Status: KnowledgeCandidate, Purpose: "Read first conversation",
		Applicability: KnowledgeScope{Page: ViewDigest(host, "/"), Landmarks: "10001"},
		Strategy:      ReadStrategy{Command: "gettext", Params: ReadParams{Selector: "tr:has([data-thread-id])"}}}
	if _, err = m.Store().update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge = append(c.Knowledge, entry)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	reopened2, err := OpenStore(m.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopened2.Read(host)
	if err != nil || after == nil {
		t.Fatalf("reopen after update: %v", err)
	}
	if len(after.Knowledge) != 1 || !reflect.DeepEqual(after.Knowledge, []KnowledgeEntry{entry}) {
		t.Fatalf("lost update: %+v", after)
	}
	if after.Revision != 4 {
		t.Fatalf("revision = %d, want 4", after.Revision)
	}

	// And the card can be removed, which is what "bridge memory rm" does.
	if err = m.Store().Remove(host); err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.Get(host); ok {
		t.Fatal("the card survived its removal")
	}
}

// The stored params must not carry a transient identifier: a ref is bound to
// one document, an operation id to one call, and a recall id to one lease.
func TestKnowledgeParamsExcludeTransientIDs(t *testing.T) {
	var params ReadParams
	if err := json.Unmarshal([]byte(`{"selector":"tr","documentId":"doc","operationId":"op","recallId":"r","text":"private"}`), &params); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(params)
	if err != nil || string(data) != `{"selector":"tr"}` {
		t.Fatalf("unexpected stored params: %s (%v)", data, err)
	}
}

func TestKnowledgeLifecycle(t *testing.T) {
	m := newTestManager(t, "browser")
	const host = "mail.example.com"
	const url = "https://mail.example.com/inbox?token=SECRET123#frag"
	const view = "https://mail.example.com/inbox"
	// ADR-0065 admits a role equality but not an attribute-presence test, so
	// the nested form names a role rather than a thread id.
	const sel = "tr:has([role=\"row\"])"
	cmd := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"selector": sel}}
	obs := core.Observation{URL: url, View: "v1", Document: "d1", Landmarks: "10001", Matched: true}
	response := core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"text":"row [PRIVATE]"}`)}

	feedback := func(id, outcome, purpose string) feedbackResult {
		t.Helper()
		params := map[string]any{"operationId": id, "outcome": outcome}
		if purpose != "" {
			params["purpose"] = purpose
		}
		raw, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: params})
		if err != nil {
			t.Fatal(err)
		}
		r, ok := raw.(feedbackResult)
		if !ok {
			t.Fatalf("unexpected result %T", raw)
		}
		return r
	}

	// --- Learn: a learnable read plus an explicit feedback. ---
	discover := m.FinishRead(cmd, obs, response)
	if discover.Eligibility != core.EligibilityCandidate {
		t.Fatalf("the read was not learnable: %+v", discover)
	}
	created := feedback(discover.OperationID, "success", "Read the first conversation")
	if created.Status != KnowledgeCandidate {
		t.Fatalf("a new strategy starts as %s, want candidate", created.Status)
	}
	if feedback(discover.OperationID, "success", "Read the first conversation") != created {
		t.Fatal("the feedback was not idempotent")
	}

	// --- Pull: the only way the strategy reaches an agent. ---
	pull, err := m.Pull(host, view)
	if err != nil {
		t.Fatal(err)
	}
	if len(pull.Strategies) != 1 {
		t.Fatalf("pull = %+v", pull.Strategies)
	}
	recallID := pull.Strategies[0].RecallID
	if recallID == "" {
		t.Fatal("the pull handed out no recall id")
	}

	// --- Execute it by recall id and report what happened. ---
	execute := func(doc string) *core.LearningInfo {
		t.Helper()
		action := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"recallId": recallID}}
		if resolveErr := m.ResolveRead(&action); resolveErr != nil {
			t.Fatalf("ResolveRead: %v", resolveErr)
		}
		if action.Params["selector"] != sel {
			t.Fatalf("the recall did not bind its target: %v", action.Params["selector"])
		}
		o := obs
		o.Document = doc
		return m.FinishRead(action, o, response)
	}

	op := execute("d2")
	if op.Eligibility != core.EligibilityRecallOnly || op.Reason != "recall" {
		t.Fatalf("a recalled read = %+v", op)
	}
	// The purpose is optional when a strategy is being validated rather than
	// created: there is nothing new to name.
	verified := feedback(op.OperationID, "success", "")
	if verified.Status != KnowledgeVerified || !verified.Counted {
		t.Fatalf("a successful recall did not verify the strategy: %+v", verified)
	}
	// The same evidence twice is not counted twice.
	dup := feedback(execute("d2").OperationID, "success", "")
	if dup.Counted {
		t.Fatal("a duplicate validation was counted")
	}
	if dup.Status != KnowledgeVerified {
		t.Fatalf("a duplicate validation changed the status: %+v", dup)
	}
	// An ambiguous outcome is not evidence either way.
	if feedback(execute("d3").OperationID, "unknown", "").Counted {
		t.Fatal("an unknown outcome was counted")
	}
	if feedback(execute("d4").OperationID, "not_applicable", "").Counted {
		t.Fatal("a not_applicable outcome was counted")
	}
	// An invalid recall makes the strategy suspect.
	invalid := feedback(execute("d5").OperationID, "invalid", "")
	if invalid.Status != KnowledgeSuspect || !invalid.Counted {
		t.Fatalf("an invalid recall = %+v, want a counted suspect", invalid)
	}
	// A success verifies it again.
	if feedback(execute("d6").OperationID, "success", "").Status != KnowledgeVerified {
		t.Fatal("a success after a suspect did not verify the strategy again")
	}
	// Two consecutive failures retire it.
	if feedback(execute("d7").OperationID, "invalid", "").Status != KnowledgeSuspect {
		t.Fatal("the first invalid did not make the strategy suspect")
	}
	if feedback(execute("d8").OperationID, "invalid", "").Status != KnowledgeRetired {
		t.Fatal("two consecutive invalids did not retire the strategy")
	}

	// A retired strategy is not offered any more.
	after, err := m.Pull(host, view)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Strategies) != 0 {
		t.Fatalf("a retired strategy was still offered: %+v", after.Strategies)
	}

	// And nothing about the page reached the card: no prose, no query
	// string, no path — the page view is stored as a digest.
	raw, err := os.ReadFile(m.Store().Path(host))
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"PRIVATE", "SECRET123", "token", "frag", "inbox"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%q reached the card file:\n%s", leak, raw)
		}
	}
}

// A candidate is refused for the same reasons the admission rules give, and
// the reason is reported, so a caller can say why.
func TestKnowledgeRejectsUnsafeOrStaleEvidence(t *testing.T) {
	m := newTestManager(t, "browser")
	cmd := core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{}}
	obs := core.Observation{URL: "https://mail.example.com/", Document: "doc", View: "v", Landmarks: "10001", Matched: true}
	cases := []struct {
		sel, reason string
	}{
		{"@e1", "ref_selector"},
		{"[data-id=private]", "attribute_value"},
		{"secret message", "non_structural_selector"},
		{"#id99", "id_selector"},
		{"input[value=\"card\"]", "attribute_value"},
	}
	for _, tc := range cases {
		cmd.Params["selector"] = tc.sel
		op := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
		if op.Eligibility != core.EligibilityNone || op.Reason != tc.reason {
			t.Fatalf("%q = %+v, want none/%s", tc.sel, op, tc.reason)
		}
		if _, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
			"operationId": op.OperationID, "outcome": "success", "purpose": "Read"}}); err == nil {
			t.Fatalf("stored %q", tc.sel)
		}
	}
	if err := m.ResolveRead(&cmd); err == nil {
		t.Fatal("missing recall accepted")
	}
}

// A strategy is scoped to one page view and one structural mask, and a lease
// on it stops working when the strategy stops standing.
func TestKnowledgeScopeAndRevocation(t *testing.T) {
	m := newTestManager(t, "browser")
	const host = "mail.example.com"
	const url = "https://mail.example.com/inbox"
	obs := core.Observation{URL: url, Document: "d1", View: "v1", Landmarks: "10001", Matched: true}
	cmd := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{}}
	read := func() *core.LearningInfo { return m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"}) }
	for _, selector := range []string{".sender", ".star", ".subject", ".time"} {
		cmd.Params["selector"] = selector
		op := read()
		if _, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
			"operationId": op.OperationID, "outcome": "success", "purpose": "Read a field"}}); err != nil {
			t.Fatal(err)
		}
	}

	// One page view, so one pull returns all four — and each one is
	// executable, because a pull that names a page mints a lease.
	pull, err := m.Pull(host, url)
	if err != nil {
		t.Fatal(err)
	}
	if len(pull.Strategies) != 4 {
		t.Fatalf("pull = %+v", pull.Strategies)
	}
	for _, s := range pull.Strategies {
		if s.RecallID == "" {
			t.Fatalf("a scoped pull handed out no recall id: %+v", s)
		}
		if s.ConditionsVerified {
			t.Fatal("a pull claimed its conditions were verified")
		}
	}

	// A different page view gets nothing: a strategy is scoped to one.
	other, err := m.Pull(host, "https://mail.example.com/sent")
	if err != nil {
		t.Fatal(err)
	}
	if len(other.Strategies) != 0 {
		t.Fatalf("a different page view returned %+v", other.Strategies)
	}

	// The same page, a different structure: the recall does not apply, and
	// the read says so rather than claiming an unknown recall.
	wrong := obs
	wrong.Landmarks = "01000"
	action := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"recallId": pull.Strategies[0].RecallID}}
	if err := m.ResolveRead(&action); err != nil {
		t.Fatal(err)
	}
	op := m.FinishRead(action, wrong, core.ResponsePayload{Status: "ok"})
	if op.Eligibility != core.EligibilityNone || op.Reason != "recall_scope_mismatch" {
		t.Fatalf("a recall on a different structure = %+v", op)
	}

	// An expired lease is refused.
	expired := pull.Strategies[1].RecallID
	m.live.recalls[expired].expires = 0
	if err := m.ResolveRead(&core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"recallId": expired}}); err == nil {
		t.Fatal("an expired recall was accepted")
	}

	// A superseded strategy is refused: the version moved on since the pull.
	superseded := pull.Strategies[2]
	if _, err := m.Store().update(host, func(c *SiteCard, _ bool) bool {
		for i := range c.Knowledge {
			if c.Knowledge[i].Strategy.Params.Selector == superseded.Selector {
				c.Knowledge[i].Version++
			}
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.ResolveRead(&core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"recallId": superseded.RecallID}}); err == nil {
		t.Fatal("a superseded strategy was still executable")
	}

	// And a deleted card is refused the same way.
	if err := m.Store().Remove(host); err != nil {
		t.Fatal(err)
	}
	if err := m.ResolveRead(&core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"recallId": pull.Strategies[3].RecallID}}); err == nil {
		t.Fatal("a deleted strategy was still executable")
	}
}
