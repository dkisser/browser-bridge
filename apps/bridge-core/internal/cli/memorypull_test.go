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
		Identity:    memory.ViewIdentity,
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

// A landing announces the memory pointer exactly once.
//
// The router attaches the pointer to the landing's result, and the CLI used to
// print it twice: once from the router's structured pointer — naming the MCP
// tool, which a CLI reader cannot run — and once from the CLI's own line. One
// pointer, one shape, one command (ADR-0064).
func TestALandingAnnouncesTheMemoryPointerOnce(t *testing.T) {
	home := memoryHome(t)
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	card := &memory.SiteCard{
		Host:        "example.com",
		Revision:    2,
		UpdatedAtMs: 1_700_000_000_000,
		Identity:    memory.ViewIdentity,
		Knowledge: []memory.KnowledgeEntry{{
			ID: "k_1", Version: 1, Purpose: "Read the article body", Status: memory.KnowledgeVerified,
			Applicability: memory.KnowledgeScope{Page: memory.ViewDigest("example.com", "/news"), Landmarks: "main"},
			Strategy:      memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "article.body"}},
		}},
	}
	if putErr := store.Put(card); putErr != nil {
		t.Fatal(putErr)
	}

	// The result the control plane actually sends: the landing carries the
	// pointer structurally.
	payload := `{"status":"ok","data":{"url":"https://example.com/news"},"learning":{"memory":{"host":"example.com","strategies":1,"pull":"memory_show(host=\"example.com\")"}}}`
	params := map[string]any{"url": "https://example.com/news", "timeout": float64(10000)}
	url, done := fakeBridge(t, serveCommand("navigate", 0, params, payload))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "navigate", "https://example.com/news")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if n := strings.Count(stdout, "learned read strategies"); n != 1 {
		t.Errorf("the landing announced the pointer %d times, want 1:\n%s", n, stdout)
	}
	if strings.Contains(stdout, "memory_show(") {
		t.Errorf("the pointer named the MCP tool instead of the CLI command:\n%s", stdout)
	}
	if !strings.Contains(stdout, "bridge memory show example.com") {
		t.Errorf("the pointer does not say how to pull:\n%s", stdout)
	}
	requireServed(t, done)
}

// The same landing in --json mode carries the pointer in the structured
// learning block — once, and without the human line on top of it.
func TestTheJSONPointerIsCarriedOnce(t *testing.T) {
	home := memoryHome(t)
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	card := &memory.SiteCard{
		Host:        "example.com",
		Revision:    2,
		UpdatedAtMs: 1_700_000_000_000,
		Identity:    memory.ViewIdentity,
		Knowledge: []memory.KnowledgeEntry{{
			ID: "k_1", Version: 1, Purpose: "Read the article body", Status: memory.KnowledgeVerified,
			Applicability: memory.KnowledgeScope{Page: memory.ViewDigest("example.com", "/news"), Landmarks: "main"},
			Strategy:      memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "article.body"}},
		}},
	}
	if putErr := store.Put(card); putErr != nil {
		t.Fatal(putErr)
	}

	payload := `{"status":"ok","data":{"url":"https://example.com/news"},"learning":{"memory":{"host":"example.com","strategies":1,"pull":"memory_show(host=\"example.com\")"}}}`
	params := map[string]any{"url": "https://example.com/news", "timeout": float64(10000)}
	url, done := fakeBridge(t, serveCommand("navigate", 0, params, payload))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "--json", "navigate", "https://example.com/news")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if n := strings.Count(stdout, `"strategies"`); n != 1 {
		t.Errorf("the JSON carried the pointer %d times, want 1:\n%s", n, stdout)
	}
	// The prose line is not part of the JSON contract.
	if strings.Contains(stdout, "[memory pointer]") {
		t.Errorf("the JSON carried the prose pointer:\n%s", stdout)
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
		Identity:    memory.ViewIdentity,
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
		Identity:    memory.ViewIdentity,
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

// A search argument that is not a url is a query, and a query takes one
// argument.
//
// The two mistakes this closes are both silent. A third argument next to a
// query used to be dropped, so the search ran for something the caller never
// asked for; and an argument that starts with a slash used to be taken for a
// url, so "/orders" was sent to the pull and came back as "the url does not
// name an http page" — a path is not a url the pull can reduce.
func TestMemorySearchTreatsAPathAsAQuery(t *testing.T) {
	memoryHome(t)
	payload := `{"status":"ok","data":{"host":"example.com","matched":false,"strategies":[]}}`
	params := map[string]any{"host": "example.com", "query": "/orders"}

	url, done := fakeBridge(t, serveCommand("memory:search", 0, params, payload))
	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "memory", "search", "example.com", "/orders")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	_ = stdout
	requireServed(t, done)
}

// A query takes one argument: the third one is refused rather than dropped.
//
// The command fails before it reaches the service, so there is no server to
// wait for.
func TestMemorySearchRefusesAThirdArgument(t *testing.T) {
	memoryHome(t)

	_, stderr, err := runCLI(t, "--server", "ws://127.0.0.1:1", "--browser", "b-1", "memory", "search", "example.com", "inbox", "extra")
	if err == nil {
		t.Fatal("a third argument next to a query was accepted")
	}
	if !strings.Contains(stderr, "query takes one argument") {
		t.Errorf("stderr = %q, want it to say the query takes one argument", stderr)
	}
}

// A batch that lands announces the pointer too.
//
// The control plane attaches the pointer to the batch's answer — the batch's
// response is the control plane's to finish — and the CLI prints it, because
// a batch that opens a page is the flow the tool description recommends and
// it must not land on a known host in silence.
func TestABatchThatLandsAnnouncesTheMemoryPointer(t *testing.T) {
	memoryHome(t)
	payload := `{"status":"ok","data":{"results":[{"index":0,"command":"navigate","tabId":7,"state":"ok","data":{"url":"https://example.com/news"}}]},"learning":{"memory":{"host":"example.com","strategies":2,"pull":"memory_show(host=\"example.com\")"}}}`
	params := map[string]any{
		"budgetMs": float64(30000),
		"commands": []any{map[string]any{"command": "navigate", "tabId": float64(7), "params": map[string]any{"url": "https://example.com/news"}}},
	}
	url, done := fakeBridge(t, serveCommand("batch", 0, params, payload))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "batch",
		`[{"command":"navigate","tabId":7,"params":{"url":"https://example.com/news"}}]`)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "[memory pointer] example.com has 2 learned read strategies") {
		t.Errorf("the batch's landing did not announce the memory pointer:\n%s", stdout)
	}
	if strings.Contains(stdout, "memory_show(") {
		t.Errorf("the pointer named the MCP tool instead of the CLI command:\n%s", stdout)
	}
	requireServed(t, done)
}
