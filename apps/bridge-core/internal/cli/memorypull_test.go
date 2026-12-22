// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

import (
	"strings"
	"testing"

	"browser-bridge/internal/memory"
)

// `bridge memory search` is the pull through the running service, and it is
// the only pull that can hand back a recall id: a recall id is a lease in the
// daemon's own process, so the command has to run where the daemon runs.
//
// The store-only pull (`bridge memory show`) runs in its own process and
// shows the stored structural selector instead.

// The search goes to the running service, not to the store: with an empty
// store on disk it still answers with the service's strategies, because the
// service is where the leases live.
func TestMemorySearchGoesThroughTheRunningService(t *testing.T) {
	memoryHome(t)
	payload := `{"status":"ok","data":{"host":"mail.example.com","matched":true,"strategies":[{"command":"gettext","purpose":"Read the inbox list","status":"verified","selector":"tr.zA","recallId":"r_abc123","conditionsVerified":false}]}}`
	params := map[string]any{"host": "mail.example.com"}

	url, done := fakeBridge(t, serveCommand("memory:search", 0, params, payload))
	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "memory", "search", "mail.example.com")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "r_abc123") {
		t.Errorf("the search did not hand back the recall id the service minted:\n%s", stdout)
	}
	if !strings.Contains(stdout, "tr.zA") {
		t.Errorf("the search did not hand back the strategy:\n%s", stdout)
	}
	requireServed(t, done)
}

// The recall id is what executes the strategy, so it has to survive the trip
// from the service to the agent's terminal.
func TestMemorySearchReturnsRecallIDs(t *testing.T) {
	memoryHome(t)
	payload := `{"status":"ok","data":{"host":"mail.example.com","matched":true,"strategies":[{"command":"gettext","purpose":"Read the inbox list","status":"verified","selector":"tr.zA","recallId":"r_lease_1"}]}}`
	params := map[string]any{"host": "mail.example.com"}

	url, done := fakeBridge(t, serveCommand("memory:search", 0, params, payload))
	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "--json", "memory", "search", "mail.example.com")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "r_lease_1") {
		t.Errorf("the recall id did not reach the caller:\n%s", stdout)
	}
	requireServed(t, done)
}

// A landing announces that the host has learned read strategies and how to
// pull them — one fixed shape, and never the strategies themselves
// (ADR-0064). The pointer is the CLI's own: the MCP landing carries it
// structurally, and the CLI has to say the same thing in prose.
func TestNavigateAnnouncesTheMemoryPointer(t *testing.T) {
	home := memoryHome(t)
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	card := &memory.SiteCard{
		Host:        "example.com",
		Revision:    2,
		UpdatedAtMs: 1_700_000_000_000,
		Knowledge: []memory.KnowledgeEntry{{
			ID: "k_1", Version: 1, Purpose: "Read the article body", Status: memory.KnowledgeVerified,
			Applicability: memory.KnowledgeScope{Page: memory.ViewDigest("example.com", "/news"), Landmarks: "main"},
			Strategy:      memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "article.body"}},
		}},
	}
	if putErr := store.Put(card); putErr != nil {
		t.Fatal(putErr)
	}

	params := map[string]any{"url": "https://example.com/news", "timeout": float64(10000)}
	payload := `{"status":"ok","data":{"url":"https://example.com/news"}}`
	url, done := fakeBridge(t, serveCommand("navigate", 0, params, payload))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "navigate", "https://example.com/news")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "[memory pointer] example.com has 1 learned read strategies") {
		t.Errorf("the landing did not announce the memory pointer:\n%s", stdout)
	}
	if !strings.Contains(stdout, "bridge memory show example.com") {
		t.Errorf("the pointer does not say how to pull:\n%s", stdout)
	}
	// The pointer is a pointer: it never carries a strategy.
	if strings.Contains(stdout, "article.body") {
		t.Errorf("the landing handed over a strategy instead of a pointer:\n%s", stdout)
	}
	requireServed(t, done)
}

// Every landing carries the pointer, not just navigate (ADR-0064). A tab
// landing answers with the tab it landed on rather than with a url, so the
// url comes out of the items list — and that branch has to work, because a
// silent parse miss there drops the pointer instead of failing.
func TestATabLandingAnnouncesTheMemoryPointer(t *testing.T) {
	home := memoryHome(t)
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	card := &memory.SiteCard{
		Host:        "example.com",
		Revision:    2,
		UpdatedAtMs: 1_700_000_000_000,
		Knowledge: []memory.KnowledgeEntry{{
			ID: "k_1", Version: 1, Purpose: "Read the article body", Status: memory.KnowledgeVerified,
			Applicability: memory.KnowledgeScope{Page: memory.ViewDigest("example.com", "/news"), Landmarks: "main"},
			Strategy:      memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "article.body"}},
		}},
	}
	if putErr := store.Put(card); putErr != nil {
		t.Fatal(putErr)
	}

	payload := `{"status":"ok","data":{"items":[{"url":"https://example.com/news","title":"News"}]}}`
	url, done := fakeBridge(t, serveCommand("tab:new", 0, map[string]any{}, payload))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "tab:new")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "[memory pointer] example.com has 1 learned read strategies") {
		t.Errorf("the tab landing did not announce the memory pointer:\n%s", stdout)
	}
	requireServed(t, done)
}

// A command that is not a landing announces nothing, whatever the url in
// its answer: a tab:list that names a site is a report, not an arrival.
func TestANonLandingCommandAnnouncesNoMemoryPointer(t *testing.T) {
	home := memoryHome(t)
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	card := &memory.SiteCard{
		Host:        "example.com",
		Revision:    2,
		UpdatedAtMs: 1_700_000_000_000,
		Knowledge: []memory.KnowledgeEntry{{
			ID: "k_1", Version: 1, Purpose: "Read the article body", Status: memory.KnowledgeVerified,
			Applicability: memory.KnowledgeScope{Page: memory.ViewDigest("example.com", "/news"), Landmarks: "main"},
			Strategy:      memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "article.body"}},
		}},
	}
	if putErr := store.Put(card); putErr != nil {
		t.Fatal(putErr)
	}

	payload := `{"status":"ok","data":{"items":[{"url":"https://example.com/news","title":"News"}]}}`
	url, done := fakeBridge(t, serveCommand("tab:list", 0, map[string]any{}, payload))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "tab:list")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if strings.Contains(stdout, "[memory pointer]") {
		t.Errorf("a command that is not a landing announced the memory pointer:\n%s", stdout)
	}
	requireServed(t, done)
}

// A host with nothing learned gets no pointer: the landing says nothing about
// memory, which is the normal case rather than an empty section.
func TestNavigateOnAnUnknownHostAnnouncesNothing(t *testing.T) {
	memoryHome(t)
	params := map[string]any{"url": "https://unknown.example/news", "timeout": float64(10000)}
	payload := `{"status":"ok","data":{"url":"https://unknown.example/news"}}`
	url, done := fakeBridge(t, serveCommand("navigate", 0, params, payload))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "navigate", "https://unknown.example/news")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if strings.Contains(stdout, "memory pointer") {
		t.Errorf("a host with nothing learned announced a pointer:\n%s", stdout)
	}
	requireServed(t, done)
}
