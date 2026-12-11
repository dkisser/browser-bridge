// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"browser-bridge/internal/core"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The batch, end to end: the real control plane, the real router, and a
// protocol-exact stand-in for the extension.
//
// The stand-in answers in the shape the extension's own batch executor
// produces — the same one `apps/extension/tests/batch-command.test.ts`
// asserts on the TypeScript side. So the two halves of the contract are
// pinned from both ends: the TS test says what the extension sends, and this
// one says what the control plane does with it.

// sendRaw sends a command envelope with a payload written out by hand, for
// the cases the shared helper's single-command shape does not cover.
func (cli *fakeCLI) sendRaw(t *testing.T, id, browserID, payload string) {
	t.Helper()
	env := core.Envelope{
		ID:        id,
		Type:      core.TypeCommand,
		BrowserID: browserID,
		Payload:   json.RawMessage(payload),
		Timestamp: time.Now().UnixMilli(),
	}
	data, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal command: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := cli.conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("cli write: %v", err)
	}
}

// serveBatch reads one batch command and answers it with the given results.
//
// The payload is asserted before the answer goes out, because a batch that
// reached the extension with the wrong shape would still produce a
// well-formed answer here and hide the mismatch.
func (fx *fakeExtension) serveBatch(wantMembers int, respondPayload string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, data, err := fx.conn.Read(ctx)
	if err != nil {
		return fmt.Errorf("extension read: %w", err)
	}
	cmd, err := core.Decode(string(data))
	if err != nil {
		return fmt.Errorf("extension decode %q: %w", data, err)
	}
	if cmd.Type != core.TypeCommand {
		return fmt.Errorf("extension got %s, want command", cmd.Type)
	}
	var payload struct {
		Command string `json:"command"`
		Params  struct {
			BudgetMs int `json:"budgetMs"`
			Commands []struct {
				Command string         `json:"command"`
				TabID   int            `json:"tabId"`
				Params  map[string]any `json:"params"`
			} `json:"commands"`
		} `json:"params"`
	}
	if uerr := json.Unmarshal(cmd.Payload, &payload); uerr != nil {
		return fmt.Errorf("command payload %s: %w", cmd.Payload, uerr)
	}
	if payload.Command != "batch" {
		return fmt.Errorf("command = %q, want batch", payload.Command)
	}
	if len(payload.Params.Commands) != wantMembers {
		return fmt.Errorf("members = %d, want %d (%s)", len(payload.Params.Commands), wantMembers, cmd.Payload)
	}
	if payload.Params.BudgetMs != core.DefaultBatchBudgetMs {
		return fmt.Errorf("budgetMs = %d, want %d", payload.Params.BudgetMs, core.DefaultBatchBudgetMs)
	}
	resp, err := json.Marshal(core.Envelope{
		ID:        cmd.ID,
		Type:      core.TypeResponse,
		BrowserID: fx.browserID,
		Payload:   json.RawMessage(respondPayload),
		Timestamp: time.Now().UnixMilli(),
	})
	if err != nil {
		return fmt.Errorf("marshal response: %w", err)
	}
	if err := fx.conn.Write(ctx, websocket.MessageText, resp); err != nil {
		return fmt.Errorf("extension write: %w", err)
	}
	return nil
}

// runBatchServer serves one batch command in the background.
func runBatchServer(fx *fakeExtension, wantMembers int, respondPayload string) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fx.serveBatch(wantMembers, respondPayload) }()
	return done
}

// connectMCP opens an MCP session against the running control plane.
func connectMCP(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: mcpURL()}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// callBatch calls the batch tool and returns the rendered text.
func callBatch(t *testing.T, session *mcp.ClientSession, commands []map[string]any) (string, *mcp.CallToolResult) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "batch",
		Arguments: map[string]any{"commands": commands},
	})
	if err != nil {
		t.Fatalf("tools/call batch: %v", err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("content = %d parts, want 1", len(result.Content))
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want text", result.Content[0])
	}
	return text.Text, result
}

// The batch's own answer: one result per member, each under its own
// heading, and a summary line whose five buckets add up to the number of
// members.
func TestMCPBatchAnswersWithOneResultPerMember(t *testing.T) {
	startApp(t, nil)
	fx := pairAndConnect(t)
	session := connectMCP(t)

	served := runBatchServer(fx, 4, `{"status":"ok","data":{"results":[
		{"index":0,"command":"navigate","tabId":1,"state":"ok","data":{"url":"https://example.com/","title":"Example Domain"}},
		{"index":1,"command":"snapshot","tabId":1,"state":"ok","data":{"snapshot":"Example Domain","truncated":false,"nodes_total":1,"nodes_emitted":1,"tier":1}},
		{"index":2,"command":"click","tabId":1,"state":"error","errCode":"batch_timeout","message":"batch timed out; this command may already have taken effect (the click may have gone through, a type may have been entered). Confirm the page state before retrying."},
		{"index":3,"command":"gethtml","tabId":1,"state":"not_started"}]}}`)

	text, result := callBatch(t, session, []map[string]any{
		{"command": "navigate", "tab_id": 1, "params": map[string]any{"url": "https://example.com/"}},
		{"command": "snapshot", "tab_id": 1, "params": map[string]any{"filter": "interactive"}},
		{"command": "click", "tab_id": 1, "params": map[string]any{"selector": "#submit"}},
		{"command": "gethtml", "tab_id": 1, "params": map[string]any{"selector": "body"}},
	})
	if result.IsError {
		t.Fatalf("batch returned an error: %s", text)
	}

	for _, want := range []string{
		"[1] navigate (tab 1) -> ok",
		`"url": "https://example.com/"`,
		"[2] snapshot (tab 1) -> ok",
		"[3] click (tab 1) -> failed: batch timeout",
		"batch timed out; this command may already have taken effect",
		"[4] gethtml (tab 1) -> not started",
		"Batch summary: 2 ok | 0 failed | 1 timed out | 1 not started | 0 stored",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the rendered batch is missing %q:\n%s", want, text)
		}
	}
	requireServed(t, served)
}

// A result too large to return is written to the data directory and reported
// as stored, with the path — and the cleanup tool can then remove it.
func TestMCPBatchStoresAnOversizedResultAndCleansItUp(t *testing.T) {
	startApp(t, nil)
	fx := pairAndConnect(t)
	session := connectMCP(t)

	big := strings.Repeat("x", core.MaxReadResultChars+1)
	served := runBatchServer(fx, 1, `{"status":"ok","data":{"results":[
		{"index":0,"command":"gethtml","tabId":1,"state":"ok","data":"`+big+`"}]}}`)

	text, result := callBatch(t, session, []map[string]any{
		{"command": "gethtml", "tab_id": 1, "params": map[string]any{"selector": "body"}},
	})
	if result.IsError {
		t.Fatalf("batch returned an error: %s", text)
	}
	if !strings.Contains(text, "-> too large, saved to a file") {
		t.Errorf("the result was not reported as stored:\n%s", text)
	}
	if !strings.Contains(text, "Batch summary: 0 ok | 0 failed | 0 timed out | 0 not started | 1 stored") {
		t.Errorf("the summary does not count the stored result:\n%s", text)
	}
	requireServed(t, served)

	// The file is on disk under the data directory, and the cleanup tool
	// finds it and removes it.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	listed, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "batch_cleanup", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("tools/call batch_cleanup: %v", err)
	}
	listedText, ok := listed.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want text", listed.Content[0])
	}
	var listing struct {
		Batches []struct {
			ID    string `json:"id"`
			Files int    `json:"files"`
		} `json:"batches"`
		DeletedFiles int `json:"deletedFiles"`
	}
	if decodeErr := json.Unmarshal([]byte(listedText.Text), &listing); decodeErr != nil {
		t.Fatalf("decode cleanup listing: %v\n%s", decodeErr, listedText.Text)
	}
	if len(listing.Batches) != 1 || listing.Batches[0].Files != 1 {
		t.Fatalf("listing = %+v, want one batch with one file", listing)
	}
	batchID := listing.Batches[0].ID
	path := filepath.Join(os.Getenv("BB_HOME"), "data", "batches", batchID+"-0.json")
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("the stored result is not on disk: %v", statErr)
	}

	removed, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "batch_cleanup",
		Arguments: map[string]any{"batch_id": batchID},
	})
	if err != nil {
		t.Fatalf("tools/call batch_cleanup: %v", err)
	}
	removedText, ok := removed.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want text", removed.Content[0])
	}
	var removal struct {
		Batches      []any `json:"batches"`
		DeletedFiles int   `json:"deletedFiles"`
	}
	if decodeErr := json.Unmarshal([]byte(removedText.Text), &removal); decodeErr != nil {
		t.Fatalf("decode cleanup result: %v\n%s", decodeErr, removedText.Text)
	}
	if removal.DeletedFiles != 1 {
		t.Errorf("deletedFiles = %d, want 1", removal.DeletedFiles)
	}
	if len(removal.Batches) != 0 {
		t.Errorf("batches = %+v, want none left", removal.Batches)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Errorf("the stored result is still on disk: %v", statErr)
	}
}

// A batch the router will not run is rejected whole, and the extension is
// never asked to run it.
func TestMCPBatchRejectsAForbiddenCommandWithoutDispatchingIt(t *testing.T) {
	startApp(t, nil)
	pairAndConnect(t)
	session := connectMCP(t)

	// No server is running: if the batch reached the extension, the call
	// would hang instead of coming back with a rejection.
	text, result := callBatch(t, session, []map[string]any{
		{"command": "navigate", "tab_id": 1, "params": map[string]any{"url": "https://example.com/"}},
		{"command": "tab:new", "tab_id": 1},
	})
	if !result.IsError {
		t.Fatalf("the forbidden batch was accepted: %s", text)
	}
	if !strings.Contains(text, "tab:new") {
		t.Errorf("the rejection does not say what is wrong: %s", text)
	}
}

// The CLI entry point reaches the same check: the batch is rejected there
// too, and the rejection comes back on the same envelope.
func TestCLIBatchIsRejectedTheSameWay(t *testing.T) {
	startApp(t, nil)
	fx := pairAndConnect(t)
	cli := connectCLI(t)

	cli.sendRaw(t, "batch-1", fx.browserID, `{"command":"batch","tabId":0,"params":{"budgetMs":30000,"commands":[
		{"command":"navigate","tabId":1,"params":{"url":"https://example.com/"}},
		{"command":"tab:close","tabId":1}]}}`)

	resp := cli.read(t)
	if resp.ID != "batch-1" {
		t.Fatalf("response id = %q, want batch-1", resp.ID)
	}
	var payload core.ResponsePayload
	mustUnmarshal(t, resp.Payload, &payload)
	if payload.Status != "error" || payload.Error != "batch_rejected" {
		t.Fatalf("payload = %s, want batch_rejected", resp.Payload)
	}
}
