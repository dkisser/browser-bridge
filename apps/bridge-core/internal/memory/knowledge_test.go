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

func TestKnowledgeSurvivesLegacyLearningAndRestart(t *testing.T) {
	m := newTestManager(t, "b-1")
	const host = "mail.example.com"
	legacy := seedCard(t, m, host)
	raw, err := os.ReadFile(m.Store().Path(host))
	if err != nil || strings.Contains(string(raw), "knowledge") {
		t.Fatalf("legacy encoding: %s, %v", raw, err)
	}
	entry := KnowledgeEntry{ID: "k1", Version: 1, Status: KnowledgeCandidate, Purpose: "Read first conversation",
		Applicability: KnowledgeScope{Page: "inbox"}, Strategy: ReadStrategy{Command: "snapshot", Params: ReadParams{Selector: "tr:has([data-thread-id])", Filter: "full"}}}
	done := make(chan error, 1)
	go func() {
		done <- m.learn.applySegment(&segment{host: host, failures: []failedCall{{command: "snapshot", sig: "selector_not_found", sel: ".missing"}}})
	}()
	_, err = m.Store().update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge = append(c.Knowledge, entry)
		return true
	})
	if learnErr := <-done; learnErr != nil || err != nil {
		t.Fatalf("learn %v, update %v", learnErr, err)
	}
	if err = m.Store().cacheCompression(legacy, "stale"); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(m.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	c, err := reopened.Read(host)
	if err != nil || c == nil {
		t.Fatalf("reopen: %v", err)
	}
	if c.Revision != legacy.Revision+2 || len(c.Failures) != len(legacy.Failures)+1 ||
		!reflect.DeepEqual(c.Map, legacy.Map) || !reflect.DeepEqual(c.Procedures, legacy.Procedures) ||
		!reflect.DeepEqual(c.Knowledge, []KnowledgeEntry{entry}) || c.Compressed == "stale" {
		t.Fatalf("lost update: %+v", c)
	}
	if err = m.Store().Remove(host); err != nil {
		t.Fatal(err)
	}
	if err = m.Store().cacheCompression(c, "deleted"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.Get(host); ok {
		t.Fatal("late compression resurrected deleted knowledge")
	}
}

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
	const sel = "tr:has([data-thread-id])"
	cmd := core.CommandPayload{Command: "snapshot", TabID: 1, Params: map[string]any{"selector": sel, "filter": "full"}}
	obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Matched: true}
	response := core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"snapshot":"row [PRIVATE]"}`)}
	feedback := func(id, outcome string) feedbackResult {
		t.Helper()
		raw, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{"operationId": id, "purpose": "Read first conversation", "outcome": outcome}})
		if err != nil {
			t.Fatal(err)
		}
		r, ok := raw.(feedbackResult)
		if !ok {
			t.Fatalf("unexpected result %T", raw)
		}
		return r
	}
	discover := m.FinishRead(cmd, obs, response)
	created := feedback(discover.OperationID, "success")
	if created.Status != KnowledgeCandidate || feedback(discover.OperationID, "success") != created {
		t.Fatal("discovery not idempotent")
	}
	t.Log("discovery ->", created.Status)
	use := func(doc, outcome string) feedbackResult {
		t.Helper()
		obs.Document = doc
		m.FinishRead(cmd, obs, response)
		result, err := m.MemoryRequest(core.CommandPayload{Command: "memory:search", TabID: 1, Params: map[string]any{"host": host}})
		if err != nil {
			t.Fatal(err)
		}
		reply, ok := result.(core.LearningInfo)
		if !ok {
			t.Fatal("missing response")
		}
		tips := reply.Recommendations
		if len(tips) != 1 || tips[0].ID == "" {
			t.Fatalf("unexpected tips %v", tips)
		}
		action := core.CommandPayload{Command: "snapshot", TabID: 1, Params: map[string]any{"recallId": tips[0].ID}}
		if err := m.ResolveRead(&action); err != nil {
			t.Fatal(err)
		}
		if action.Params["selector"] != sel || action.Params["documentId"] != doc || action.Params["_view"] != obs.View {
			t.Fatal("unbound read")
		}
		op := m.FinishRead(action, obs, response)
		status := feedback(op.OperationID, outcome)
		t.Logf("%s: %s -> %s counted=%v", doc, outcome, status.Status, status.Counted)
		return status
	}
	if use("d2", "success").Status != KnowledgeVerified || use("d2", "success").Counted {
		t.Fatal("duplicate validation")
	}
	if use("d3", "unknown").Counted || use("d4", "not_applicable").Counted {
		t.Fatal("ambiguous result counted")
	}
	if use("d5", "invalid").Status != KnowledgeSuspect || len(m.LandingAdvice(host, 1, "")) != 0 {
		t.Fatal("suspect still recommended")
	}
	if use("d6", "success").Status != KnowledgeVerified || use("d7", "invalid").Status != KnowledgeSuspect || use("d8", "invalid").Status != KnowledgeRetired {
		t.Fatal("transition failed")
	}
	if len(m.LandingAdvice(host, 1, "")) != 0 {
		t.Fatal("retired recommendation")
	}
	raw, err := os.ReadFile(m.Store().Path(host))
	if err != nil || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "#inbox") {
		t.Fatal("card privacy")
	}
}

func TestKnowledgeRejectsUnsafeOrStaleEvidence(t *testing.T) {
	m := newTestManager(t, "browser")
	cmd := core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{}}
	obs := core.Observation{URL: "https://mail.example.com/", Document: "doc", View: "v", Matched: true}
	for _, sel := range []string{"@e1", "[data-id=private]", "secret message", "#id99", "input[value=\"card\"]"} {
		cmd.Params["selector"] = sel
		op := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
		if _, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{"operationId": op.OperationID, "outcome": "success", "purpose": "Read"}}); err == nil {
			t.Fatalf("stored %q", sel)
		}
	}
	if err := m.ResolveRead(&cmd); err == nil {
		t.Fatal("missing recall accepted")
	}
}

func TestKnowledgeScopeBudgetAndRevocation(t *testing.T) {
	m := newTestManager(t, "browser")
	const host = "mail.example.com"
	const url = "https://mail.example.com/#inbox"
	obs := core.Observation{URL: url, Document: "d1", View: "v1", Landmarks: "10001", Matched: true}
	cmd := core.CommandPayload{Command: "snapshot", TabID: 1, Params: map[string]any{}}
	read := func() *core.LearningInfo { return m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"}) }
	for _, selector := range []string{".sender", ".star", ".subject", ".time"} {
		cmd.Params["selector"] = selector
		op := read()
		_, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{"operationId": op.OperationID, "outcome": "success", "purpose": "Read field"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if tips := m.LandingAdvice(host, 1, url); len(tips) != 3 || tips[0].ID != "" {
		t.Fatalf("landing advice %v", tips)
	}
	obs.Document = "d2"
	obs.Landmarks = "01000"
	if len(read().Recommendations) > 0 {
		t.Fatal("different structure")
	}
	obs.Landmarks = "10001"
	obs.URL = url + "/detail"
	if len(read().Recommendations) > 0 {
		t.Fatal("different view")
	}
	obs.URL = url
	tips := read().Recommendations
	if len(tips) != 3 || tips[0].ID == "" {
		t.Fatal("need three executable strategies")
	}
	t.Log("landing = 3 advice, other view or structure = 0, matching page = 3 executable")
	try := func(tab int, id string) error {
		return m.ResolveRead(&core.CommandPayload{Command: "snapshot", TabID: tab, Params: map[string]any{"recallId": id}})
	}
	if try(2, tips[0].ID) == nil {
		t.Fatal("cross tab")
	}
	m.live.recalls[tips[0].ID].expires = 0
	if try(1, tips[0].ID) == nil {
		t.Fatal("expired")
	}
	if _, err := m.Store().update(host, func(c *SiteCard, _ bool) bool { c.Knowledge[1].Version++; return true }); err != nil {
		t.Fatal(err)
	}
	if try(1, tips[1].ID) == nil {
		t.Fatal("superseded")
	}
	if err := m.Store().Remove(host); err != nil {
		t.Fatal(err)
	}
	if try(1, tips[2].ID) == nil {
		t.Fatal("deleted")
	}
	t.Log("rejected cross-tab, expired, superseded and deleted IDs")
}

func TestKnowledgeAutoNeedsVerifiedPage(t *testing.T) {
	m := newTestManager(t, "browser")
	const url = "https://mail.example.com/#inbox"
	cmd := core.CommandPayload{Command: "snapshot", TabID: 1}
	obs := core.Observation{Probe: true, URL: url, Document: "doc", View: "view", Landmarks: "10001"}
	probe := func(o core.Observation) *core.LearningInfo {
		return m.FinishRead(cmd, o, core.ResponsePayload{Status: "ok"})
	}
	if probe(obs) != nil {
		t.Fatal("empty store bypassed tree")
	}
	_, err := m.Store().update("mail.example.com", func(c *SiteCard, _ bool) bool {
		for _, status := range []KnowledgeStatus{KnowledgeCandidate, KnowledgeVerified, KnowledgeSuspect} {
			c.Knowledge = append(c.Knowledge, KnowledgeEntry{ID: string(status), Status: status, Purpose: "Read item", Strategy: ReadStrategy{Command: "gettext", Params: ReadParams{Selector: ".item"}}, Applicability: KnowledgeScope{Page: fingerprint(url), Landmarks: obs.Landmarks}})
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	wrong := obs
	wrong.URL = "https://mail.example.com/#sent"
	if probe(wrong) != nil {
		t.Fatal("domain alone bypassed tree")
	}
	wrong = obs
	wrong.Landmarks = "00000"
	if probe(wrong) != nil || len(m.live.operations) != 0 || len(m.live.recalls) != 0 {
		t.Fatal("mismatched probe created evidence")
	}
	for range 2 {
		info := probe(obs)
		if info == nil || len(info.Recommendations) != 1 || info.Recommendations[0].Status != "verified" || info.Recommendations[0].ID == "" {
			t.Fatalf("auto %+v", info)
		}
	}
}
