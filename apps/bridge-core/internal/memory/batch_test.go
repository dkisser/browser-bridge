// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"testing"

	"browser-bridge/internal/core"
)

// A batch brings two outcomes that are not failures, and the trace is what a
// strategy is learned from — a lesson filed there that was never observed is
// worse than no lesson at all.
//
// The two outcomes are a command that ran out of the batch’s budget (it may
// well have taken effect — the budget ran out, not the site) and a command
// that never started (it was never dispatched, so nothing was learned from
// it at all).
//
// The half of this that used to live in the learner is gone with it
// (ADR-0064): there is no failure tier for the learner to file these in.
// What is left is the trace record, and that is what this file pins.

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
