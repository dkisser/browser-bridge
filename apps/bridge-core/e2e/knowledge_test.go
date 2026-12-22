// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package e2e

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	"browser-bridge/internal/core"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestKnowledgeMCP walks the pull model end to end (ADR-0064).
//
// Real MCP and router transports; only the extension is simulated. The
// chain is the one ADR-0064 defines:
//
//  1. a snapshot observes the page and carries no site knowledge;
//  2. a scoped read earns an operation id and a candidate eligibility;
//  3. an explicit success creates a candidate in the store;
//  4. a pull returns that strategy with a recall id and unverified conditions;
//  5. the recalled strategy executes without observing the tab first;
//  6. a read outside the recalled scope is not counted as an adoption;
//  7. a landing announces that there is something to pull — and nothing more.
func TestKnowledgeMCP(t *testing.T) {
	startApp(t, nil)
	fx := pairAndConnect(t)
	ctx := t.Context()
	client := mcp.NewClient(&mcp.Implementation{Name: "memory", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: mcpURL()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	type answer struct {
		text      string
		failure   bool
		structure map[string]any
		err       error
	}
	invoke := func(name string, a map[string]any) answer {
		r, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: a})
		if callErr != nil {
			return answer{err: callErr}
		}
		txt, ok := r.Content[0].(*mcp.TextContent)
		if !ok {
			return answer{err: errors.New("non-text response")}
		}
		structure, _ := r.StructuredContent.(map[string]any)
		return answer{text: txt.Text, failure: r.IsError, structure: structure}
	}

	const (
		pageURL   = "https://mail.example.com/inbox"
		otherURL  = "https://mail.example.com/other"
		landmarks = "10001"
		selector  = "tr[role=\"row\"]"
	)

	// read runs one browser command. The fake extension answers with the
	// data the caller names and reports the observation the control plane
	// believes: the page the tab is on, and whether the target matched.
	//
	// The dispatched command comes back with the answer, so the test can
	// assert on what the extension was actually asked to do — that is the
	// only place the execution recheck's inputs are visible.
	read := func(name string, args map[string]any, obsURL string, data map[string]any) (core.CommandPayload, answer) {
		t.Helper()
		done := make(chan answer, 1)
		go func() { done <- invoke(name, args) }()
		e := fx.read(t)
		var c core.CommandPayload
		if err := json.Unmarshal(e.Payload, &c); err != nil {
			t.Fatal(err)
		}
		o := core.Observation{URL: obsURL, View: "v1", Document: "d1", Landmarks: landmarks, Matched: c.Params["selector"] != nil}
		if data == nil {
			data = map[string]any{}
		}
		data["_memory"] = o
		payload, _ := json.Marshal(map[string]any{"status": "ok", "data": data})
		fx.send(core.Envelope{ID: e.ID, Type: core.TypeResponse, BrowserID: fx.browserID, Payload: payload})
		return c, <-done
	}

	// 1. A snapshot observes and nothing else.
	c, snap := read("snapshot", map[string]any{"tab_id": 1}, pageURL, map[string]any{
		"documentId": "d1",
		"url":        pageURL,
		"title":      "Mail",
		"snapshot":   "Page: Mail | " + pageURL + "\nrow @e1",
	})
	if snap.err != nil || snap.failure {
		t.Fatalf("snapshot: %+v", snap)
	}
	if c.Command != "snapshot" {
		t.Fatalf("command = %q, want snapshot", c.Command)
	}
	if c.Params["filter"] != "interactive" {
		t.Fatalf("the default filter is %v, want interactive (ADR-0064 removed auto)", c.Params["filter"])
	}
	if !strings.Contains(snap.text, "document_id: d1") {
		t.Fatalf("the snapshot lost the document id: %s", snap.text)
	}
	if !strings.Contains(snap.text, "operation_id: op_") {
		t.Fatalf("the snapshot lost the learning plumbing: %s", snap.text)
	}
	// The site knowledge is the thing ADR-0064 took out of the snapshot.
	for _, banned := range []string{"recall_id", "recommendation", "learned read strategies", "site map"} {
		if strings.Contains(snap.text, banned) {
			t.Fatalf("the snapshot carried site knowledge (%q): %s", banned, snap.text)
		}
	}

	// The auto filter is gone: the schema is closed and the call is refused
	// before any command is built.
	bad := invoke("snapshot", map[string]any{"tab_id": 1, "filter": "auto"})
	if bad.err == nil && !bad.failure {
		t.Fatalf("the removed auto filter was accepted: %s", bad.text)
	}

	// 2. A scoped read is a candidate, and earns an operation id.
	c, html := read("get_html", map[string]any{"tab_id": 1, "selector": selector}, pageURL, map[string]any{"html": "<tr>row</tr>"})
	if html.err != nil || html.failure {
		t.Fatalf("get_html: %+v", html)
	}
	if c.Command != "gethtml" {
		t.Fatalf("command = %q, want gethtml", c.Command)
	}
	if !strings.Contains(html.text, "learning_eligibility: candidate (structural_css)") {
		t.Fatalf("the scoped read is not a candidate: %s", html.text)
	}
	opID := regexp.MustCompile("op_[a-f0-9-]+").FindString(html.text)
	if opID == "" {
		t.Fatalf("no operation id in %s", html.text)
	}

	// 3. An explicit success creates the candidate. Nothing else does: there
	//    is no passive learner left to write it.
	fb := invoke("memory_feedback", map[string]any{
		"operation_id": opID,
		"outcome":      "success",
		"purpose":      "Read the first row",
	})
	if fb.err != nil || fb.failure {
		t.Fatalf("feedback: %+v", fb)
	}
	if !strings.Contains(fb.text, "candidate") {
		t.Fatalf("the feedback did not create a candidate: %s", fb.text)
	}

	// 4. The pull. It is a store read: the conditions it lists are unverified
	//    and it hands over a recall id.
	show := invoke("memory_show", map[string]any{"host": "mail.example.com", "url": pageURL})
	if show.err != nil || show.failure {
		t.Fatalf("memory_show: %+v", show)
	}
	if !strings.Contains(show.text, "conditions are unverified") {
		t.Fatalf("the pull does not label its conditions unverified: %s", show.text)
	}
	if !strings.Contains(show.text, "Read the first row") {
		t.Fatalf("the pull did not return the learned strategy: %s", show.text)
	}
	if !strings.Contains(show.text, selector) {
		t.Fatalf("the pull did not return the structural selector: %s", show.text)
	}
	recallID := regexp.MustCompile("r_[a-f0-9-]{36}").FindString(show.text)
	if recallID == "" {
		t.Fatalf("the pull returned no recall id: %s", show.text)
	}

	// The same key through the daemon's search: a pull with no tab in it.
	search := invoke("memory_search", map[string]any{"host": "mail.example.com", "url": pageURL})
	if search.err != nil || search.failure {
		t.Fatalf("memory_search: %+v", search)
	}
	if !strings.Contains(search.text, "\"purpose\":\"Read the first row\"") {
		t.Fatalf("the search did not return the strategy: %s", search.text)
	}
	if !strings.Contains(search.text, "\"conditionsVerified\":false") {
		t.Fatalf("the search did not label the conditions unverified: %s", search.text)
	}
	// Each pull mints its own lease: a recall id is a lease in this
	// process, not an identifier of the strategy.
	searchRecall := regexp.MustCompile("r_[a-f0-9-]{36}").FindString(search.text)
	if searchRecall == "" {
		t.Fatalf("the search returned no recall id: %s", search.text)
	}
	if searchRecall == recallID {
		t.Fatalf("two pulls minted the same recall id (%s); a lease is not an identifier", searchRecall)
	}

	// 5. The recalled strategy executes without observing the tab first.
	//    The dispatch is the whole contract: the control plane hands the
	//    extension the selector and the scope, and the extension is what
	//    refuses when the scope does not hold.
	c, use := read("get_html", map[string]any{"tab_id": 1, "recall_id": recallID}, pageURL, map[string]any{"html": "<tr>row</tr>"})
	if use.err != nil || use.failure {
		t.Fatalf("the recalled read: %+v", use)
	}
	if c.Command != "gethtml" {
		t.Fatalf("command = %q, want gethtml", c.Command)
	}
	if c.Params["selector"] != selector {
		t.Fatalf("the recall did not carry the stored selector: %v", c.Params["selector"])
	}
	if c.Params["_recall"] != true {
		t.Fatalf("the recall was not marked as one: %v", c.Params["_recall"])
	}
	if c.Params["_scope_host"] != "mail.example.com" {
		t.Fatalf("the recall did not carry the host it is scoped to: %v", c.Params["_scope_host"])
	}
	if c.Params["_scope_path"] != "/inbox" {
		t.Fatalf("the recall did not carry the path it is scoped to: %v", c.Params["_scope_path"])
	}
	if c.Params["_landmarks"] != landmarks {
		t.Fatalf("the recall did not carry the landmark mask: %v", c.Params["_landmarks"])
	}
	if c.Params["recallId"] != nil {
		t.Fatalf("the recall id travelled to the extension: %v", c.Params["recallId"])
	}
	if !strings.Contains(use.text, "<tr>row</tr>") {
		t.Fatalf("the recalled read did not return the page: %s", use.text)
	}

	// 6. The control plane's half of the execution recheck: a read that
	//    falls outside the scope the recall was issued for is not an
	//    adoption, and reporting success on it is refused.
	_, off := read("get_html", map[string]any{"tab_id": 1, "recall_id": recallID}, otherURL, map[string]any{"html": "<tr>row</tr>"})
	if off.err != nil || off.failure {
		t.Fatalf("the read outside the scope: %+v", off)
	}
	offOp := regexp.MustCompile("op_[a-f0-9-]+").FindString(off.text)
	if offOp == "" {
		t.Fatalf("no operation id in %s", off.text)
	}
	refused := invoke("memory_feedback", map[string]any{
		"operation_id": offOp,
		"outcome":      "success",
		"purpose":      "Read the first row",
	})
	if refused.err != nil {
		t.Fatalf("feedback outside the scope: %+v", refused)
	}
	if !refused.failure {
		t.Fatalf("a read outside the recalled scope was counted as an adoption: %s", refused.text)
	}
	if refused.structure["error"] != "read_not_learnable" {
		t.Fatalf("the refusal code is %v, want read_not_learnable: %+v", refused.structure["error"], refused.structure)
	}
	if refused.structure["reason"] != "recall_scope_mismatch" {
		t.Fatalf("the refusal reason is %v, want recall_scope_mismatch: %+v", refused.structure["reason"], refused.structure)
	}

	// 7. A landing announces the pointer and nothing else.
	_, nav := read("navigate", map[string]any{"tab_id": 2, "url": pageURL}, pageURL, map[string]any{"url": pageURL, "title": "Mail"})
	if nav.err != nil || nav.failure {
		t.Fatalf("navigate: %+v", nav)
	}
	if !strings.Contains(nav.text, "memory: mail.example.com has") {
		t.Fatalf("the landing did not carry the memory pointer: %s", nav.text)
	}
	if !strings.Contains(nav.text, "pull them with") {
		t.Fatalf("the pointer does not say how to pull: %s", nav.text)
	}
	if strings.Contains(nav.text, "Read the first row") {
		t.Fatalf("the landing carried the strategy itself: %s", nav.text)
	}
}
