// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package e2e

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"browser-bridge/internal/core"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestFeedbackErrorContractMCP exercises the real MCP and router transports:
// distinct error codes + hints in StructuredContent, retry with the same
// operation_id after a purpose failure, and explicit read eligibility.
func TestFeedbackErrorContractMCP(t *testing.T) {
	t.Setenv("BRIDGE_MEMORY_API_KEY", "")
	startApp(t, nil)
	fx := pairAndConnect(t)
	ctx := t.Context()
	client := mcp.NewClient(&mcp.Implementation{Name: "feedback", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: mcpURL()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	invoke := func(name string, a map[string]any) *mcp.CallToolResult {
		t.Helper()
		r, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: a})
		if callErr != nil {
			t.Fatalf("%s: %v", name, callErr)
		}
		return r
	}
	resultText := func(r *mcp.CallToolResult) string {
		t.Helper()
		txt, ok := r.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("non-text response %T", r.Content[0])
		}
		return txt.Text
	}
	readHTML := func(tabID int, selector string) (string, string) {
		t.Helper()
		args := map[string]any{"tab_id": tabID}
		if selector != "" {
			args["selector"] = selector
		}
		done := make(chan *mcp.CallToolResult, 1)
		go func() { done <- invoke("get_html", args) }()
		e := fx.read(t)
		var c core.CommandPayload
		if err := json.Unmarshal(e.Payload, &c); err != nil {
			t.Fatal(err)
		}
		obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001", Matched: true}
		payload, _ := json.Marshal(map[string]any{"status": "ok", "data": map[string]any{"html": "<tr>row</tr>", "_memory": obs}})
		fx.send(core.Envelope{ID: e.ID, Type: core.TypeResponse, BrowserID: fx.browserID, Payload: payload})
		r := <-done
		txt := resultText(r)
		id := regexp.MustCompile(`op_[a-f0-9-]+`).FindString(txt)
		if id == "" {
			t.Fatalf("no operation_id in %s", txt)
		}
		return txt, id
	}

	body, opID := readHTML(1, `tr[role="row"]`)
	if !strings.Contains(body, "learning_eligibility: candidate (structural_css)") {
		t.Fatalf("role selector read missing eligibility: %s", body)
	}

	fb := func(id string, extra map[string]any) *mcp.CallToolResult {
		t.Helper()
		args := map[string]any{"operation_id": id, "outcome": "success"}
		for k, v := range extra {
			args[k] = v
		}
		return invoke("memory_feedback", args)
	}
	wantCode := func(r *mcp.CallToolResult, code string) map[string]any {
		t.Helper()
		if !r.IsError {
			t.Fatalf("expected %s, got success: %+v", code, r)
		}
		sc, ok := r.StructuredContent.(map[string]any)
		if !ok || sc["error"] != code {
			t.Fatalf("StructuredContent = %#v, want error=%s", r.StructuredContent, code)
		}
		if hint, _ := sc["hint"].(string); hint == "" {
			t.Fatalf("missing next-step hint: %#v", sc)
		}
		return sc
	}

	// 1. Missing purpose -> purpose_required, then retry same operation_id.
	wantCode(fb(opID, nil), "purpose_required")
	// 2. Invalid purpose -> invalid_purpose + reason, then retry same operation_id.
	bad := wantCode(fb(opID, map[string]any{"purpose": "Read alice@example.com"}), "invalid_purpose")
	if bad["reason"] != "disallowed_characters" {
		t.Fatalf("reason = %v", bad["reason"])
	}
	ok := fb(opID, map[string]any{"purpose": "Read the first email's subject."})
	if ok.IsError || !strings.Contains(resultText(ok), "candidate") {
		t.Fatalf("retry after purpose fix failed: %+v", ok)
	}

	// 3. Unknown operation -> unknown_operation.
	wantCode(fb("op_unknown", map[string]any{"purpose": "Read row"}), "unknown_operation")

	// 4. Whole-page read -> none (whole_page) and read_not_learnable.
	done := make(chan *mcp.CallToolResult, 1)
	go func() { done <- invoke("snapshot", map[string]any{"tab_id": 2, "filter": "full"}) }()
	e := fx.read(t)
	obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001", Matched: false}
	payload, _ := json.Marshal(map[string]any{"status": "ok", "data": map[string]any{"documentId": "d1", "snapshot": "tree", "_memory": obs}})
	fx.send(core.Envelope{ID: e.ID, Type: core.TypeResponse, BrowserID: fx.browserID, Payload: payload})
	snapText := resultText(<-done)
	if !strings.Contains(snapText, "learning_eligibility: none (whole_page)") {
		t.Fatalf("whole-page snapshot missing eligibility: %s", snapText)
	}
	fullID := regexp.MustCompile(`op_[a-f0-9-]+`).FindString(snapText)
	fullErr := wantCode(fb(fullID, map[string]any{"purpose": "Read row"}), "read_not_learnable")
	if fullErr["reason"] != "whole_page" {
		t.Fatalf("whole page reason = %v", fullErr["reason"])
	}
}
