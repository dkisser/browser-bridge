// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// The tests in this file pin ADR-0064: a snapshot observes and nothing else,
// memory is delivered only by a pull, a read strategy is scoped to a page
// view, and learning has exactly one path.
//
// They stand on their own — their own manager, their own fixtures — so the
// behaviours they pin do not depend on how another file happens to build its
// store.

// pullManager is a Manager over a fresh directory.
func pullManager(t *testing.T) *Manager {
	t.Helper()
	m, err := New(Options{DataDir: t.TempDir(), BrowserID: "browser-test"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// seedStrategy writes one read strategy for a page view, standing in for a
// learner that has already run.
func seedStrategy(t *testing.T, m *Manager, rawURL, selector, purpose string) string {
	t.Helper()
	host, path, ok := ViewKey(rawURL)
	if !ok {
		t.Fatalf("ViewKey(%q) failed", rawURL)
	}
	view := ViewDigest(host, path)
	_, err := m.store.update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge = append(c.Knowledge, KnowledgeEntry{
			ID:            "k_" + core.NewID(),
			Version:       1,
			Status:        KnowledgeVerified,
			Purpose:       purpose,
			Strategy:      ReadStrategy{Command: "gettext", Params: ReadParams{Selector: selector}},
			Applicability: KnowledgeScope{Page: view, Landmarks: "10001"},
		})
		return true
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	return host
}

// learnableRead is one read that a strategy can be learned from.
func learnableRead(m *Manager, url, selector string) *core.LearningInfo {
	cmd := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"selector": selector}}
	obs := core.Observation{URL: url, Document: "d1", View: "v1", Landmarks: "10001", Matched: true}
	return m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
}

func TestAPullIsScopedToOnePageView(t *testing.T) {
	m := pullManager(t)
	seedStrategy(t, m, "https://mail.example.com/inbox", "tr.zA", "Read the first conversation")
	seedStrategy(t, m, "https://mail.example.com/sent", "tr.zB", "Read the last sent mail")

	scoped, err := m.Pull("mail.example.com", "https://mail.example.com/inbox")
	if err != nil {
		t.Fatal(err)
	}
	if !scoped.Matched || scoped.View != "/inbox" {
		t.Fatalf("pull = %+v", scoped)
	}
	if len(scoped.Strategies) != 1 || scoped.Strategies[0].Purpose != "Read the first conversation" {
		t.Fatalf("strategies = %+v", scoped.Strategies)
	}
	// The conditions are unverified: a pull reads the store and checks
	// nothing against a page, so what it lists are the conditions the
	// strategy requires, not ones that have been confirmed.
	if scoped.Strategies[0].ConditionsVerified {
		t.Fatal("a pull claimed its conditions were verified")
	}

	// Without a url every strategy for the host comes back, labelled as
	// matched to no page.
	all, err := m.Pull("mail.example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	if all.Matched {
		t.Fatalf("an unscoped pull claimed to be matched to a page: %+v", all)
	}
	if len(all.Strategies) != 2 {
		t.Fatalf("unscoped pull = %+v", all.Strategies)
	}
	// And an unscoped pull hands out nothing executable: there is no page
	// for the strategy to be scoped to.
	for _, s := range all.Strategies {
		if s.RecallID != "" {
			t.Fatalf("an unscoped pull issued a recall id: %+v", s)
		}
	}
}

func TestARecalledStrategyRunsWithoutObservingTheTabFirst(t *testing.T) {
	m := pullManager(t)
	host := seedStrategy(t, m, "https://mail.example.com/inbox", "tr.zA", "Read the first conversation")

	pull, err := m.Pull(host, "https://mail.example.com/inbox")
	if err != nil {
		t.Fatal(err)
	}
	if len(pull.Strategies) != 1 || pull.Strategies[0].RecallID == "" {
		t.Fatalf("pull = %+v", pull)
	}

	// The tab was never observed: no snapshot, no page digest, no live page
	// for it. The entry point is no longer snapshot-first, and a strategy
	// scoped to a page view does not need an observation of this tab to be
	// tried.
	cmd := core.CommandPayload{Command: "gettext", TabID: 42, Params: map[string]any{"recallId": pull.Strategies[0].RecallID}}
	if err := m.ResolveRead(&cmd); err != nil {
		t.Fatalf("ResolveRead: %v", err)
	}
	if cmd.Params["selector"] != "tr.zA" {
		t.Fatalf("selector = %v", cmd.Params["selector"])
	}
	if cmd.Params["_landmarks"] != "10001" || cmd.Params["_scope_host"] != host || cmd.Params["_scope_path"] != "/inbox" {
		t.Fatalf("the applicability conditions did not travel: %v", cmd.Params)
	}
	if cmd.Params["_recall"] != true {
		t.Fatal("the read was not marked as a recall")
	}
	// And the read stays scoped: there is no path by which a recalled read
	// becomes a whole-page one.
	if cmd.Params["selector"] == nil {
		t.Fatal("the recall was left without a target")
	}
}

func TestARecallRefusesAnOverrideAndARetiredStrategy(t *testing.T) {
	m := pullManager(t)
	host := seedStrategy(t, m, "https://mail.example.com/inbox", "tr.zA", "Read the first conversation")
	pull, err := m.Pull(host, "https://mail.example.com/inbox")
	if err != nil {
		t.Fatal(err)
	}
	id := pull.Strategies[0].RecallID

	for _, key := range []string{"selector", "filter", "expected"} {
		cmd := core.CommandPayload{Command: "gettext", TabID: 42, Params: map[string]any{"recallId": id, key: "tr.other"}}
		err := m.ResolveRead(&cmd)
		if err == nil {
			t.Fatalf("an override of %q was accepted", key)
		}
		var me *core.MemoryError
		if !asMemoryError(err, &me) || me.Code != "recall_override" {
			t.Fatalf("override %q = %v", key, err)
		}
	}

	// Once the strategy is retired, the recall is refused: the pull handed
	// out a lease on knowledge that no longer stands.
	if _, err := m.store.update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge[0].Status = KnowledgeRetired
		return true
	}); err != nil {
		t.Fatal(err)
	}
	cmd := core.CommandPayload{Command: "gettext", TabID: 42, Params: map[string]any{"recallId": id}}
	if err := m.ResolveRead(&cmd); err == nil {
		t.Fatal("a retired strategy was still executable")
	}
}

func TestThePageViewDropsTheQueryAndTheFragmentButNotIDSegments(t *testing.T) {
	host, path, ok := ViewKey("https://mail.example.com/inbox?page=2#top")
	if !ok || host != "mail.example.com" || path != "/inbox" {
		t.Fatalf("ViewKey = %q %q %v", host, path, ok)
	}
	// The url that carried a query and a fragment names the same view as the
	// bare path, and the view's identity is that digest. Comparing the two
	// is the assertion that can fail: a ViewKey that stopped stripping the
	// query would give a different digest here.
	if ViewDigest(host, path) != ViewDigest("mail.example.com", "/inbox") {
		t.Fatal("the query or the fragment changed the view's identity")
	}
	if ViewDigest("mail.example.com", "/inbox") == ViewDigest("mail.example.com", "/sent") {
		t.Fatal("two different views share one digest")
	}
	// ID-shaped path segments are different views and learn separately.
	if ViewDigest("mail.example.com", "/orders/12345") == ViewDigest("mail.example.com", "/orders/12346") {
		t.Fatal("ID-shaped path segments were collapsed")
	}

	// A pull with a different query finds the same strategies: the query
	// string is not part of the view's identity.
	m := pullManager(t)
	seedStrategy(t, m, "https://mail.example.com/inbox", "tr.zA", "Read the first conversation")
	withQuery, err := m.Pull("mail.example.com", "https://mail.example.com/inbox?page=2")
	if err != nil {
		t.Fatal(err)
	}
	if len(withQuery.Strategies) != 1 {
		t.Fatalf("a changed query string lost the strategies: %+v", withQuery.Strategies)
	}
}

func TestTheCapEvictsTheLeastRecentlyAdoptedStrategy(t *testing.T) {
	m := pullManager(t)
	host := seedStrategy(t, m, "https://mail.example.com/inbox", "tr.s0", "Read the first entry")
	// Fill the cap, each entry older than the last.
	if _, err := m.store.update(host, func(c *SiteCard, _ bool) bool {
		for i := 1; i < maxStrategies; i++ {
			c.Knowledge = append(c.Knowledge, KnowledgeEntry{
				ID:              "k_" + core.NewID(),
				Version:         1,
				Status:          KnowledgeVerified,
				Purpose:         "Read an entry",
				Strategy:        ReadStrategy{Command: "gettext", Params: ReadParams{Selector: "tr.s" + itoa(i)}},
				Applicability:   KnowledgeScope{Page: ViewDigest(host, "/inbox"), Landmarks: "10001"},
				LastAdoptedAtMs: int64(i + 1),
			})
		}
		c.Knowledge[0].LastAdoptedAtMs = 1
		return true
	}); err != nil {
		t.Fatal(err)
	}

	info := learnableRead(m, "https://mail.example.com/inbox", "tr.new")
	if info == nil || info.Eligibility != core.EligibilityCandidate {
		t.Fatalf("the read was not learnable: %+v", info)
	}
	if _, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
		"operationId": info.OperationID, "outcome": "success", "purpose": "Read a new thing"}}); err != nil {
		t.Fatal(err)
	}

	card, err := m.store.Read(host)
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Knowledge) != maxStrategies {
		t.Fatalf("the cap was not held: %d entries", len(card.Knowledge))
	}
	// The victim is the least recently adopted one — not a refusal, and not
	// whichever entry happened to be first.
	for _, k := range card.Knowledge {
		if k.LastAdoptedAtMs == 1 && k.Strategy.Params.Selector == "tr.s0" {
			t.Fatal("the least recently adopted strategy was not the one evicted")
		}
	}
}

func TestSilenceNeverDemotesAVerifiedStrategy(t *testing.T) {
	m := pullManager(t)
	host := seedStrategy(t, m, "https://mail.example.com/inbox", "tr.zA", "Read the first conversation")
	if _, err := m.store.update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge[0].LastAdoptedAtMs = 4242
		return true
	}); err != nil {
		t.Fatal(err)
	}
	// Pulling is not adopting: the strategy is read, not used.
	if _, err := m.Pull(host, "https://mail.example.com/inbox"); err != nil {
		t.Fatal(err)
	}
	card, err := m.store.Read(host)
	if err != nil {
		t.Fatal(err)
	}
	if card.Knowledge[0].Status != KnowledgeVerified {
		t.Fatalf("silence demoted the strategy: %s", card.Knowledge[0].Status)
	}
	if card.Knowledge[0].LastAdoptedAtMs != 4242 {
		t.Fatalf("the last-adopted time moved without an adoption: %d", card.Knowledge[0].LastAdoptedAtMs)
	}
}

func TestTheLandingPointerIsFixedShapeAndCarriesNoStrategy(t *testing.T) {
	m := pullManager(t)
	seedStrategy(t, m, "https://mail.example.com/inbox", "tr.zA", "Read the first conversation")

	p := m.LandingPointer("navigate", "mail.example.com", 7)
	if p == nil {
		t.Fatal("a host with a learned strategy produced no pointer")
	}
	if p.Host != "mail.example.com" || p.Strategies != 1 {
		t.Fatalf("pointer = %+v", p)
	}
	if !strings.Contains(p.Pull, "memory_show") {
		t.Fatalf("the pointer does not say how to pull: %q", p.Pull)
	}
	// It never carries the strategies themselves: a landing that handed them
	// over would be handing a claim about the site over inside a result the
	// agent was about to trust as an observation.
	if strings.Contains(p.Pull, "tr.zA") || strings.Contains(p.Pull, "first conversation") {
		t.Fatalf("the pointer carried a strategy: %q", p.Pull)
	}
	// A host with nothing learned says nothing at all.
	if p := m.LandingPointer("navigate", "other.example.com", 7); p != nil {
		t.Fatalf("an empty host produced a pointer: %+v", p)
	}
	// And only a landing carries one.
	if p := m.LandingPointer("gettext", "mail.example.com", 7); p != nil {
		t.Fatalf("a read produced a pointer: %+v", p)
	}
}

func TestAReadWithNoLandmarksCannotCreateAStrategy(t *testing.T) {
	m := pullManager(t)
	cmd := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"selector": "tr.zA"}}
	obs := core.Observation{URL: "https://mail.example.com/inbox", Document: "d1", View: "v1", Matched: true}
	info := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
	if info == nil || info.Eligibility != core.EligibilityNone || info.Reason != "landmarks_required" {
		t.Fatalf("a landmarkless read was learnable: %+v", info)
	}
	if _, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
		"operationId": info.OperationID, "outcome": "success", "purpose": "Read a thing"}}); err == nil {
		t.Fatal("a landmarkless read created a strategy")
	}
}

func TestAPullNeverOffersAStrategyWithNoLandmarkCondition(t *testing.T) {
	m := pullManager(t)
	host := seedStrategy(t, m, "https://mail.example.com/inbox", "tr.zA", "Read the first conversation")
	// A strategy whose landmark condition is missing could never be applied:
	// the execution check compares the stored mask against the page's own.
	if _, err := m.store.update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge[0].Applicability.Landmarks = ""
		return true
	}); err != nil {
		t.Fatal(err)
	}
	pull, err := m.Pull(host, "https://mail.example.com/inbox")
	if err != nil {
		t.Fatal(err)
	}
	if len(pull.Strategies) != 0 {
		t.Fatalf("a strategy with no landmark condition was offered: %+v", pull.Strategies)
	}
}

func TestAPullSurfacesACardThatWillNotParse(t *testing.T) {
	m := pullManager(t)
	const host = "mail.example.com"
	if err := os.WriteFile(m.Store().Path(host), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A card that will not parse is an error, not an empty host: the two
	// answers lead a reader to opposite conclusions.
	if _, err := m.Pull(host, ""); err == nil {
		t.Fatal("a broken card read as an empty host")
	}
	if _, err := PullStore(m.store, host, ""); err == nil {
		t.Fatal("the store-only pull read a broken card as an empty host")
	}
}

// asMemoryError is errors.As for the memory error type, kept local so this
// file does not depend on how another file spells it.
func asMemoryError(err error, target **core.MemoryError) bool {
	for err != nil {
		if me, ok := err.(*core.MemoryError); ok {
			*target = me
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// itoa is strconv.Itoa, kept local so this file's imports stay small.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

// A card written before the Page View identity is not served.
//
// Its strategies are scoped by a digest of the whole url, and no page view
// produces that digest — so no pull could ever return one of them as a
// recallable strategy, and counting them would announce knowledge the store
// cannot serve. The next write retires them: the file keeps them, the store
// stops serving them.
func TestACardFromBeforeThePageViewIdentityIsNotServed(t *testing.T) {
	m := pullManager(t)
	host := "mail.example.com"
	legacy := &SiteCard{
		Host: host, Revision: 2, UpdatedAtMs: 1_700_000_000_000,
		Knowledge: []KnowledgeEntry{{
			ID: "k_old", Version: 1, Status: KnowledgeVerified, Purpose: "Read the inbox list",
			Strategy:      ReadStrategy{Command: "gettext", Params: ReadParams{Selector: "tr.zA"}},
			Applicability: KnowledgeScope{Page: fingerprint("https://mail.example.com/inbox"), Landmarks: "10001"},
		}},
	}
	data, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(m.Store().Path(host), data, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	res, err := m.Pull(host, "https://mail.example.com/inbox")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Strategies) != 0 {
		t.Errorf("the pull served %d strategies from a card written before the Page View identity", len(res.Strategies))
	}
	if p := m.LandingPointer("navigate", host, 1); p != nil {
		t.Errorf("the pointer announced knowledge the store cannot serve: %+v", p)
	}

	// The next write retires the old strategy and tags the card.
	if _, updErr := m.store.update(host, func(c *SiteCard, _ bool) bool { return true }); updErr != nil {
		t.Fatal(updErr)
	}
	after, err := m.Store().Read(host)
	if err != nil || after == nil {
		t.Fatalf("read after the write: %v", err)
	}
	if after.Identity != ViewIdentity {
		t.Errorf("the card is still untagged: %q", after.Identity)
	}
	for _, k := range after.Knowledge {
		if k.ID == "k_old" && k.Status != KnowledgeRetired {
			t.Errorf("the old strategy is %q, want retired", k.Status)
		}
	}
}
