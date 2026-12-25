// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// The rendering is what an agent actually reads, and it exists to say two
// things about the strategies it lists: they were read from the store, and
// their conditions have not been checked against anything. A strategy whose
// conditions have not been checked is a hypothesis, and the reader has to be
// able to tell it from a fact.

func TestRenderPullSaysTheStrategiesAreUnverified(t *testing.T) {
	res := PullResult{
		Host:    "mail.example.com",
		View:    "/inbox",
		Matched: true,
		Strategies: []StrategyAt{{
			Command: "gettext", Purpose: "Read the first conversation", Status: "verified",
			Selector: "tr.zA", View: "/inbox", Landmarks: "10001",
		}},
	}
	got := RenderPull(res)
	if !strings.Contains(got, PullLabel) {
		t.Errorf("the rendering is not labelled:\n%s", got)
	}
	if !strings.Contains(got, "unverified") {
		t.Errorf("the rendering does not say the conditions are unverified:\n%s", got)
	}
	if !strings.Contains(got, "mail.example.com") {
		t.Errorf("the rendering does not name the host:\n%s", got)
	}
	if !strings.Contains(got, "tr.zA") {
		t.Errorf("the rendering does not name the selector:\n%s", got)
	}
}

func TestRenderPullNamesTheRecallIDAndTheConditions(t *testing.T) {
	res := PullResult{
		Host:    "mail.example.com",
		View:    "/inbox",
		Matched: true,
		Strategies: []StrategyAt{{
			Command: "gettext", Purpose: "Read the first conversation", Status: "verified",
			Selector: "tr.zA", RecallID: "r_abc", View: "/inbox", Landmarks: "10001",
			LastAdoptedAtMs: 1700000000000,
		}},
	}
	got := RenderPull(res)
	for _, want := range []string{"r_abc", "path=/inbox", "landmarks=10001", "last adopted"} {
		if !strings.Contains(got, want) {
			t.Errorf("the rendering is missing %q:\n%s", want, got)
		}
	}
}

// A pull without a url returns every strategy for the host, and it has to
// say that none of them is scoped to a page the reader is on.
func TestRenderPullWithoutAMatchingPageSaysSo(t *testing.T) {
	res := PullResult{
		Host: "mail.example.com",
		Note: "no strategies have been learned for this host yet",
		Strategies: []StrategyAt{{
			Command: "gettext", Purpose: "Read the first conversation", Status: "verified",
			Selector: "tr.zA",
		}},
	}
	got := RenderPull(res)
	if !strings.Contains(got, "matched to no page") {
		t.Errorf("an unscoped pull does not say it matched no page:\n%s", got)
	}
	if !strings.Contains(got, res.Note) {
		t.Errorf("the note did not reach the rendering:\n%s", got)
	}
}

// The bound bites, and it says so: a silently shortened list reads as "these
// are all of them", and the strategies that fell off the end are exactly the
// ones a reader would have wanted to see.
func TestRenderPullTruncatesToTheBudgetAndSaysSo(t *testing.T) {
	res := PullResult{Host: "mail.example.com", View: "/inbox", Matched: true}
	for i := 0; i < 60; i++ {
		res.Strategies = append(res.Strategies, StrategyAt{
			Command:   "gettext",
			Purpose:   fmt.Sprintf("Read the %dth entry in the inbox list", i),
			Status:    "verified",
			Selector:  fmt.Sprintf("tr.s%d", i),
			RecallID:  fmt.Sprintf("r_%d", i),
			View:      "/inbox",
			Landmarks: "10001",
		})
	}
	got := RenderPull(res)
	if estimateTokens(got) > DefaultPullTokens+60 {
		t.Errorf("the rendering is %d tokens, over the %d budget:\n%s", estimateTokens(got), DefaultPullTokens, got)
	}
	if !strings.Contains(got, "truncated") {
		t.Errorf("a truncated rendering does not say so:\n%s", got)
	}
}

// The pull's own answers: a caller that asks for the wrong thing gets a
// code, not a wrong answer. A host with nothing learned is not an error —
// it is the normal state of the world — but it says so.
func TestPullRefusesWhatItCannotAnswer(t *testing.T) {
	m := newTestManager(t, "b-1")
	cases := []struct {
		name, host, url, code string
	}{
		{"no host", "", "", "host_required"},
		{"a url that names no page", "mail.example.com", "about:blank", "invalid_url"},
		{"a url from another host", "mail.example.com", "https://other.example.com/inbox", "host_mismatch"},
	}
	for _, tc := range cases {
		_, err := m.Pull(tc.host, tc.url)
		var me *core.MemoryError
		if !errors.As(err, &me) || me.Code != tc.code {
			t.Errorf("%s: pull error = %v, want %s", tc.name, err, tc.code)
		}
	}

	// A host with no card is not an error, and it says so.
	res, err := m.Pull("mail.example.com", "")
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if len(res.Strategies) != 0 || res.Note == "" {
		t.Fatalf("pull = %+v, want no strategies and a note", res)
	}
	if res.Matched {
		t.Fatalf("a pull without a url claimed to be matched to a page: %+v", res)
	}
}

// The pointer is one fixed shape: the host has learned something, and here
// is how to pull it. It never carries the strategies themselves.
func TestPointerNoteCarriesTheCountAndThePull(t *testing.T) {
	note := PointerNote("mail.example.com", 3, `memory_show(host="mail.example.com")`)
	for _, want := range []string{"mail.example.com", "3", "memory_show", "unverified"} {
		if !strings.Contains(note, want) {
			t.Errorf("the pointer is missing %q: %q", want, note)
		}
	}
}

// The count is the only part of the answer that cannot be wrong in a way
// that matters, so it counts the strategies that could actually be used:
// not retired, and still passing the admission rules.
func TestStrategyCountSkipsWhatCannotBeUsed(t *testing.T) {
	usable := func(id string, status KnowledgeStatus, purpose, command, selector string) KnowledgeEntry {
		return KnowledgeEntry{
			ID: id, Status: status, Purpose: purpose,
			Strategy:      ReadStrategy{Command: command, Params: ReadParams{Selector: selector}},
			Applicability: KnowledgeScope{Page: ViewDigest("x.test", "/inbox"), Landmarks: "10001"},
		}
	}
	landmarkless := usable("k7", KnowledgeVerified, "Read the seventh entry", "gettext", "tr.zG")
	landmarkless.Applicability.Landmarks = ""
	card := &SiteCard{Host: "x.test", Identity: ViewIdentity, Knowledge: []KnowledgeEntry{
		usable("k1", KnowledgeVerified, "Read the first entry", "gettext", "tr.zA"),
		usable("k2", KnowledgeCandidate, "Read the second entry", "gettext", "tr.zB"),
		// Not a read command.
		usable("k3", KnowledgeVerified, "Read the third entry", "click", "tr.zC"),
		// No purpose.
		usable("k4", KnowledgeVerified, "", "gettext", "tr.zD"),
		// A ref selector is bound to one document.
		usable("k5", KnowledgeVerified, "Read the fifth entry", "gettext", "@e1"),
		// Retired.
		usable("k6", KnowledgeRetired, "Read the sixth entry", "gettext", "tr.zF"),
		// No landmark condition: the execution check compares the stored
		// mask against the page's own, so this could never be applied.
		landmarkless,
	}}
	if got := StrategyCount(card); got != 2 {
		t.Errorf("StrategyCount = %d, want 2", got)
	}
	if got := StrategyCount(nil); got != 0 {
		t.Errorf("StrategyCount(nil) = %d, want 0", got)
	}
	// A card written before the Page View identity holds strategies that no
	// page view can match, so the count must not claim them.
	legacy := &SiteCard{Host: "x.test", Knowledge: card.Knowledge}
	if got := StrategyCount(legacy); got != 0 {
		t.Errorf("StrategyCount(legacy card) = %d, want 0", got)
	}
}
