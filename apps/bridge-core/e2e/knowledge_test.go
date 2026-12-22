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

// Use real MCP and router transports. Only the extension is simulated.
func TestKnowledgeMCP(t *testing.T) {
	t.Setenv("BRIDGE_MEMORY_API_KEY", "")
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
		text    string
		failure bool
		err     error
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
		return answer{text: txt.Text, failure: r.IsError}
	}
	verified := false
	read := func(args map[string]any, doc string, fail bool) string {
		t.Helper()
		done := make(chan answer, 1)
		go func() { done <- invoke("snapshot", args) }()
		e := fx.read(t)
		var c core.CommandPayload
		if json.Unmarshal(e.Payload, &c) != nil || c.Params["_observe"] != true || c.Params["recallId"] != nil {
			t.Fatalf("dispatch %s", e.Payload)
		}
		if args["recall_id"] != nil && (c.Params["documentId"] != doc || c.Params["_view"] != "view" || c.Params["selector"] != "tr:has([data-thread-id])") {
			t.Fatalf("unscoped replay: %s", e.Payload)
		}
		const url = "https://mail.example.com/#inbox"
		obs := core.Observation{URL: url, View: "view", Document: doc, Landmarks: "10001", Matched: c.Params["selector"] != nil}
		probe := args["recall_id"] == nil && args["selector"] == nil && (args["filter"] == nil || args["filter"] == "auto")
		if probe != (c.Params["_context"] == true) {
			t.Fatalf("wrong observation mode: %s", e.Payload)
		}
		if probe {
			data, _ := json.Marshal(map[string]any{"status": "ok", "data": map[string]any{"documentId": doc, "url": url, "title": "Mail", "mode": "context", "_memory": obs}})
			fx.send(core.Envelope{ID: e.ID, Type: core.TypeResponse, BrowserID: fx.browserID, Payload: data})
			if verified {
				r := <-done
				if r.err != nil || r.failure || !strings.Contains(r.text, "mode: context") || !strings.Contains(r.text, "snapshot recall_id=r_") || strings.Contains(r.text, "nodes") || strings.Contains(r.text, "_memory") {
					t.Fatalf("context: %+v", r)
				}
				return r.text
			}
			e = fx.read(t)
			var tree core.CommandPayload
			if json.Unmarshal(e.Payload, &tree) != nil || tree.Params["filter"] != "interactive" || tree.Params["documentId"] != doc || tree.Params["_context"] != nil {
				t.Fatalf("fallback: %s", e.Payload)
			}
		}
		payload, _ := json.Marshal(map[string]any{"status": "ok", "data": map[string]any{"documentId": doc, "snapshot": "Page: Mail | https://mail.example.com/#inbox\nrow @e1", "_memory": obs}})
		if fail {
			payload = json.RawMessage(`{"status":"error","error":"Element not found: tr"}`)
		}
		fx.send(core.Envelope{ID: e.ID, Type: core.TypeResponse, BrowserID: fx.browserID, Payload: payload})
		r := <-done
		if r.err != nil || r.failure != fail || !strings.Contains(r.text, "operation_id: op_") || strings.Contains(r.text, "_memory") {
			t.Fatalf("read %+v", r)
		}
		return r.text
	}
	feedback := func(text, outcome, want string) {
		t.Helper()
		id := regexp.MustCompile(`op_[a-f0-9-]+`).FindString(text)
		r := invoke("memory_feedback", map[string]any{"operation_id": id, "purpose": "Read first mail", "outcome": outcome})
		if r.err != nil || r.failure || !strings.Contains(r.text, want) {
			t.Fatalf("feedback %+v", r)
		}
		t.Log("feedback", outcome, "->", want)
	}
	initial := read(map[string]any{"tab_id": 1, "selector": "tr:has([data-thread-id])", "filter": "full"}, "d1", false)
	feedback(initial, "success", "candidate")
	next := read(map[string]any{"tab_id": 1}, "d2", false)
	id := regexp.MustCompile(`r_[a-f0-9-]{36}`).FindString(next)
	if id == "" {
		t.Fatal(next)
	}
	use := map[string]any{"tab_id": 1, "recall_id": id}
	feedback(read(use, "d2", false), "success", "verified")
	verified = true
	read(map[string]any{"tab_id": 1, "filter": "auto"}, "d2", false)
	read(map[string]any{"tab_id": 1}, "d2", false)
	read(map[string]any{"tab_id": 1, "filter": "interactive"}, "d2", false)
	t.Log("candidate -> interactive with tips; verified -> context on repeated auto; explicit interactive -> tree")
	search := invoke("memory_search", map[string]any{"tab_id": 1, "host": "mail.example.com", "query": "first"})
	if search.err != nil || !strings.Contains(search.text, "snapshot recall_id=") {
		t.Fatalf("search %+v", search)
	}
	feedback(read(use, "d2", true), "unknown", `"counted":false`)
}
