// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"testing"

	"browser-bridge/internal/core"
)

// A batch brings two outcomes that are not failures, and the failure tier is
// the one a site card trusts most — the tier that is injected as "Observed to
// fail here (do not repeat)". A lesson filed there that was never observed
// is worse than no lesson at all.
//
// The two outcomes are a command that ran out of the batch's budget (it may
// well have taken effect — the budget ran out, not the site) and a command
// that never started (it was never dispatched, so nothing was learned from
// it at all).

func TestBatchTimeoutIsNotRecordedAsAFailure(t *testing.T) {
	m := newTestManager(t, "b-1")
	recordNavigate(t, m, "e1", "https://news.example.com/", 1)

	m.RecordCommand("e2#0", "click", "news.example.com", 1, map[string]any{"selector": "#more"})
	m.RecordResult("e2#0", "click", "news.example.com", 1, core.ResponsePayload{
		Status:  "error",
		Error:   core.BatchTimeoutCode,
		Message: "batch timed out",
	})

	recs, _, _, err := m.Stream().ReadFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range recs {
		if r.Command != "click" || r.Kind != KindResponse {
			continue
		}
		found = true
		if r.Outcome != OutcomeTimeout {
			t.Errorf("outcome = %q, want %q", r.Outcome, OutcomeTimeout)
		}
		if r.ErrCode != core.BatchTimeoutCode {
			t.Errorf("errCode = %q, want %q", r.ErrCode, core.BatchTimeoutCode)
		}
	}
	if !found {
		t.Fatal("the timed-out command was not recorded at all")
	}
}

func TestNotStartedIsNotRecordedAsAFailure(t *testing.T) {
	m := newTestManager(t, "b-1")
	recordNavigate(t, m, "e1", "https://news.example.com/", 1)

	m.RecordCommand("e2#1", "click", "news.example.com", 1, map[string]any{"selector": "#more"})
	m.RecordResult("e2#1", "click", "news.example.com", 1, core.ResponsePayload{
		Status:  "error",
		Error:   core.BatchNotStartedCode,
		Message: "the batch ran out of budget first",
	})

	recs, _, _, err := m.Stream().ReadFrom(0)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range recs {
		if r.Command != "click" || r.Kind != KindResponse {
			continue
		}
		found = true
		if r.Outcome != OutcomeSkipped {
			t.Errorf("outcome = %q, want %q", r.Outcome, OutcomeSkipped)
		}
	}
	if !found {
		t.Fatal("the command that never started was not recorded at all")
	}
}

// The learner is the second half of the rule: even if a record somehow
// carries the timeout outcome, it must not end up in the failure tier.
func TestLearnerKeepsABatchTimeoutOutOfTheFailureTier(t *testing.T) {
	l, s, store := newLearner(t)
	b := newBuilder(t, s)
	b.landing("https://news.example.com/")

	env := b.env("batch")
	_ = s.Append(TraceRecord{Kind: KindCommand, AtMs: b.tick(), Envelope: env, Command: "click", TabID: b.tab,
		Args: map[string]any{"selector": ".entry-content"}})
	_ = s.Append(TraceRecord{Kind: KindResponse, AtMs: b.tick(), Envelope: env, Command: "click", TabID: b.tab,
		Outcome: OutcomeTimeout, ErrCode: core.BatchTimeoutCode, ErrMsg: "batch timed out"})

	if err := l.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// Nothing was learned, so nothing should have been written: a bare
	// landing does not mint a card either, and a timeout must not add the
	// failure that would have minted one.
	if hosts := store.Hosts(); len(hosts) != 0 {
		t.Errorf("hosts = %v, want none: a timeout is not evidence about the site", hosts)
	}
	if card, ok := store.Get("news.example.com"); ok && len(card.Failures) != 0 {
		t.Errorf("failures = %+v, want none: a timeout is not evidence about the site", card.Failures)
	}
}

func TestLearnerKeepsANotStartedCommandOutOfTheFailureTier(t *testing.T) {
	l, s, store := newLearner(t)
	b := newBuilder(t, s)
	b.landing("https://news.example.com/")

	env := b.env("batch")
	_ = s.Append(TraceRecord{Kind: KindCommand, AtMs: b.tick(), Envelope: env, Command: "click", TabID: b.tab,
		Args: map[string]any{"selector": ".entry-content"}})
	_ = s.Append(TraceRecord{Kind: KindResponse, AtMs: b.tick(), Envelope: env, Command: "click", TabID: b.tab,
		Outcome: OutcomeSkipped, ErrCode: core.BatchNotStartedCode})

	if err := l.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if hosts := store.Hosts(); len(hosts) != 0 {
		t.Errorf("hosts = %v, want none: a command that never ran is not evidence", hosts)
	}
	if card, ok := store.Get("news.example.com"); ok && len(card.Failures) != 0 {
		t.Errorf("failures = %+v, want none: a command that never ran is not evidence", card.Failures)
	}
}
