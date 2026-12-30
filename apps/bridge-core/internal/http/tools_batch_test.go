// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"browser-bridge/internal/core"
)

// The two batch tools: the one that runs a batch, and the one that cleans up
// after it.
//
// The batch tool is a translation layer — MCP arguments in, one wire command
// out — so what is worth testing is the translation: the members keep their
// own params, the tab id is spelled the way the wire spells it, and the
// budget is the batch's, not the tool's.

// newBatchServer is newTestServer with a data directory, because the cleanup
// tool reads and writes the batch result files.
func newBatchServer(t *testing.T, router *fakeRouter, dataDir string) *MCPServer {
	t.Helper()
	return NewMCP(MCPOptions{
		Router:         router,
		Registry:       fakeRegistry{browsers: []core.BrowserConnection{onlineBrowser("b-1")}},
		DefaultTimeout: 10 * time.Second,
		Version:        "0.3.2",
		Logger:         log.New(io.Discard, "", 0),
		DataDir:        dataDir,
	})
}

// batchResult answers with a batch result the way the router finalizes it.
//
// The counts are the router's contribution — it is the side that turns an
// oversized result into a stored one, so it is the only side that knows
// which bucket a member ended in (ADR-0045). The tool renders what the
// router finalized; the fake router stands in for the whole path, so it
// finalizes the same way.
func batchResult(t *testing.T, results string) func(capturedCommand) (core.ResponsePayload, bool) {
	return func(capturedCommand) (core.ResponsePayload, bool) {
		var parsed core.BatchResult
		if err := json.Unmarshal(json.RawMessage(`{"results":[`+results+`]}`), &parsed); err != nil {
			panic("fake router: undecodable batch result: " + err.Error())
		}
		data := core.FinalizeBatch(t.TempDir(), "batch-1", parsed.Results)
		raw, err := json.Marshal(data)
		if err != nil {
			panic("fake router: marshal batch result: " + err.Error())
		}
		return core.ResponsePayload{Status: "ok", Data: raw}, true
	}
}

func TestBatchToolSendsOneCommandCarryingTheMembers(t *testing.T) {
	router := &fakeRouter{script: batchResult(t, "")}
	srv := newBatchServer(t, router, t.TempDir())
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch", map[string]any{
		"commands": []map[string]any{
			{"command": "navigate", "tab_id": 7, "params": map[string]any{"url": "https://a.test/"}},
			{"command": "snapshot", "tab_id": 7, "params": map[string]any{"filter": "interactive"}},
		},
	})
	if result.IsError {
		t.Fatalf("batch failed: %s", resultText(t, result))
	}

	captured := router.captured()
	if len(captured) != 1 {
		t.Fatalf("the router got %d commands, want 1", len(captured))
	}
	if captured[0].command != core.BatchCommandName {
		t.Errorf("command = %q, want %q", captured[0].command, core.BatchCommandName)
	}
	if captured[0].tabID != 0 {
		t.Errorf("tab id = %d, want 0: a batch carries its members' tabs, not one of its own", captured[0].tabID)
	}

	budget, ok := captured[0].params["budgetMs"].(float64)
	if !ok || budget != float64(core.DefaultBatchBudgetMs) {
		t.Errorf("budgetMs = %v, want %d", captured[0].params["budgetMs"], core.DefaultBatchBudgetMs)
	}
	members, ok := captured[0].params["commands"].([]any)
	if !ok || len(members) != 2 {
		t.Fatalf("commands = %v, want 2 members", captured[0].params["commands"])
	}
	first, ok := members[0].(map[string]any)
	if !ok {
		t.Fatalf("member 0 = %v, want an object", members[0])
	}
	if first["command"] != "navigate" {
		t.Errorf("member 0 command = %v, want navigate", first["command"])
	}
	// The tab id is the wire's spelling, not the tool's: the member is the
	// command it stands for, spelled exactly like the command.
	if first["tabId"] != float64(7) {
		t.Errorf("member 0 tabId = %v, want 7", first["tabId"])
	}
	memberParams, ok := first["params"].(map[string]any)
	if !ok || memberParams["url"] != "https://a.test/" {
		t.Errorf("member 0 params = %v, want the navigate params passed through", first["params"])
	}
}

func TestBatchToolUsesTheStatedBudget(t *testing.T) {
	router := &fakeRouter{script: batchResult(t, "")}
	srv := newBatchServer(t, router, t.TempDir())
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch", map[string]any{
		"commands":   []map[string]any{{"command": "snapshot", "tab_id": 7}},
		"timeout_ms": 5000,
	})
	if result.IsError {
		t.Fatalf("batch failed: %s", resultText(t, result))
	}

	captured := router.captured()
	if len(captured) != 1 {
		t.Fatalf("the router got %d commands, want 1", len(captured))
	}
	if budget := captured[0].params["budgetMs"]; budget != float64(5000) {
		t.Errorf("budgetMs = %v, want 5000", budget)
	}
}

// A budget below the floor would spend the last of the window before the
// batch could report anything. The schema refuses one, which is the
// contract an MCP client meets; the clamp in core covers the paths the
// schema does not (the CLI's --timeout).
func TestBatchToolRefusesABudgetBelowTheFloor(t *testing.T) {
	router := &fakeRouter{}
	srv := newBatchServer(t, router, t.TempDir())
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch", map[string]any{
		"commands":   []map[string]any{{"command": "snapshot", "tab_id": 7}},
		"timeout_ms": 1,
	})
	if !result.IsError {
		t.Fatalf("a budget of 1ms was accepted: %s", resultText(t, result))
	}
	if !strings.Contains(resultText(t, result), "minimum") {
		t.Errorf("the error does not say what is wrong: %s", resultText(t, result))
	}
	if len(router.captured()) != 0 {
		t.Errorf("the router got %v, want nothing", router.captured())
	}
}

func TestBatchToolRendersEveryResult(t *testing.T) {
	router := &fakeRouter{script: batchResult(t, `
		{"index":0,"command":"navigate","tabId":7,"state":"ok","data":{"url":"https://a.test/"}},
		{"index":1,"command":"click","tabId":7,"state":"error","errCode":"batch_timeout","message":"batch timed out"}`)}
	srv := newBatchServer(t, router, t.TempDir())
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch", map[string]any{
		"commands": []map[string]any{
			{"command": "navigate", "tab_id": 7},
			{"command": "click", "tab_id": 7},
		},
	})
	if result.IsError {
		t.Fatalf("batch failed: %s", resultText(t, result))
	}

	text := resultText(t, result)
	for _, want := range []string{
		"[1] navigate (tab 7) -> ok",
		`"url": "https://a.test/"`,
		"[2] click (tab 7) -> failed: batch timeout",
		"batch timed out",
		"Batch summary: 1 ok | 0 failed | 1 timed out | 0 not started | 0 stored",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the rendered batch is missing %q:\n%s", want, text)
		}
	}
}

func TestBatchToolRejectsAnEmptyBatch(t *testing.T) {
	router := &fakeRouter{}
	srv := newBatchServer(t, router, t.TempDir())
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch", map[string]any{"commands": []map[string]any{}})
	if !result.IsError {
		t.Fatalf("an empty batch was accepted: %s", resultText(t, result))
	}
	if !strings.Contains(resultText(t, result), "minItems") {
		t.Errorf("the error does not say what is wrong: %s", resultText(t, result))
	}
	if len(router.captured()) != 0 {
		t.Errorf("the router got %v, want nothing", router.captured())
	}
}

// seedBatchFiles writes a couple of batch result files.
func seedBatchFiles(t *testing.T, dataDir string) {
	t.Helper()
	for _, spec := range []struct {
		id    string
		index int
	}{
		{"batch-a", 0},
		{"batch-a", 1},
		{"batch-b", 0},
	} {
		if _, _, err := core.WriteBatchResult(dataDir, spec.id, spec.index, json.RawMessage(`{"html":"<p>hi</p>"}`)); err != nil {
			t.Fatalf("seed %s: %v", spec.id, err)
		}
	}
}

func TestBatchCleanupListsTheResultFiles(t *testing.T) {
	dataDir := t.TempDir()
	seedBatchFiles(t, dataDir)
	srv := newBatchServer(t, &fakeRouter{}, dataDir)
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch_cleanup", map[string]any{})
	if result.IsError {
		t.Fatalf("batch_cleanup failed: %s", resultText(t, result))
	}

	var out struct {
		Batches      []core.BatchFile `json:"batches"`
		DeletedFiles int              `json:"deletedFiles"`
	}
	if err := json.Unmarshal([]byte(resultText(t, result)), &out); err != nil {
		t.Fatalf("decode cleanup result: %v\n%s", err, resultText(t, result))
	}
	if len(out.Batches) != 2 {
		t.Fatalf("batches = %+v, want 2", out.Batches)
	}
	if out.DeletedFiles != 0 {
		t.Errorf("deletedFiles = %d, want 0: listing deletes nothing", out.DeletedFiles)
	}
	ids := map[string]bool{}
	for _, b := range out.Batches {
		ids[b.ID] = true
	}
	if !ids["batch-a"] || !ids["batch-b"] {
		t.Errorf("batches = %+v, want batch-a and batch-b", out.Batches)
	}
}

func TestBatchCleanupDeletesOneBatch(t *testing.T) {
	dataDir := t.TempDir()
	seedBatchFiles(t, dataDir)
	srv := newBatchServer(t, &fakeRouter{}, dataDir)
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch_cleanup", map[string]any{"batch_id": "batch-a"})
	if result.IsError {
		t.Fatalf("batch_cleanup failed: %s", resultText(t, result))
	}

	var out struct {
		Batches      []core.BatchFile `json:"batches"`
		DeletedFiles int              `json:"deletedFiles"`
		FreedBytes   int64            `json:"freedBytes"`
	}
	if err := json.Unmarshal([]byte(resultText(t, result)), &out); err != nil {
		t.Fatalf("decode cleanup result: %v", err)
	}
	if out.DeletedFiles != 2 {
		t.Errorf("deletedFiles = %d, want 2", out.DeletedFiles)
	}
	if out.FreedBytes == 0 {
		t.Error("freedBytes = 0, want the freed size")
	}
	if len(out.Batches) != 1 || out.Batches[0].ID != "batch-b" {
		t.Errorf("batches = %+v, want only batch-b left", out.Batches)
	}
	if _, err := os.Stat(filepath.Join(dataDir, core.BatchesDirName, "batch-a-0.json")); !os.IsNotExist(err) {
		t.Errorf("batch-a's file is still there: %v", err)
	}
}

func TestBatchCleanupDeletesEveryBatch(t *testing.T) {
	dataDir := t.TempDir()
	seedBatchFiles(t, dataDir)
	srv := newBatchServer(t, &fakeRouter{}, dataDir)
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch_cleanup", map[string]any{"all": true})
	if result.IsError {
		t.Fatalf("batch_cleanup failed: %s", resultText(t, result))
	}

	var out struct {
		Batches      []core.BatchFile `json:"batches"`
		DeletedFiles int              `json:"deletedFiles"`
	}
	if err := json.Unmarshal([]byte(resultText(t, result)), &out); err != nil {
		t.Fatalf("decode cleanup result: %v", err)
	}
	if out.DeletedFiles != 3 {
		t.Errorf("deletedFiles = %d, want 3", out.DeletedFiles)
	}
	if len(out.Batches) != 0 {
		t.Errorf("batches = %+v, want none left", out.Batches)
	}
}

// Asking for both is a mistake, not a request for something bigger.
func TestBatchCleanupRefusesBothAnIDAndAll(t *testing.T) {
	srv := newBatchServer(t, &fakeRouter{}, t.TempDir())
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch_cleanup", map[string]any{"batch_id": "batch-a", "all": true})
	if !result.IsError {
		t.Fatalf("both were accepted: %s", resultText(t, result))
	}
	if !strings.Contains(resultText(t, result), "not both") {
		t.Errorf("the error does not say what is wrong: %s", resultText(t, result))
	}
}

// A batch id is a name and not a path: one carrying a separator never
// reaches the filesystem.
func TestBatchCleanupRefusesAPathLikeID(t *testing.T) {
	dataDir := t.TempDir()
	seedBatchFiles(t, dataDir)
	srv := newBatchServer(t, &fakeRouter{}, dataDir)
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch_cleanup", map[string]any{"batch_id": "../escape"})
	if !result.IsError {
		t.Fatalf("a path-like id was accepted: %s", resultText(t, result))
	}
	files, err := core.ListBatchFiles(dataDir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(files) != 2 {
		t.Errorf("batches = %+v, want the files still there", files)
	}
}

// TestBatchToolRejectsAMemberMissingTabID: a batch member that acts on a tab
// and carries no tab_id used to reach the extension with no tab to look up,
// where its origin resolved to null and the member became an unapprovable
// origin_blocked. The tool knows which commands take a tab, so it refuses
// here with an error that names the member and the missing field.
func TestBatchToolRejectsAMemberMissingTabID(t *testing.T) {
	needsTab := []string{
		"navigate", "goBack", "goForward", "refresh", "tab:switch",
		"click", "type", "select", "scroll", "hover",
		"gettext", "gethtml", "snapshot", "screenshot", "pageinfo",
		"wait:element", "wait:navigation",
	}
	for _, command := range needsTab {
		t.Run(command, func(t *testing.T) {
			// The script answers so today's failure is the accepted call
			// rather than a ten-second transport timeout.
			router := &fakeRouter{script: batchResult(t, "")}
			srv := newBatchServer(t, router, t.TempDir())
			session := newTestClient(t, srv)

			result := callTool(t, session, "batch", map[string]any{
				"commands": []map[string]any{
					{"command": "navigate", "tab_id": 7, "params": map[string]any{"url": "https://a.test/"}},
					{"command": command},
				},
			})
			if !result.IsError {
				t.Fatalf("a %s member without tab_id was accepted: %s", command, resultText(t, result))
			}
			text := resultText(t, result)
			for _, want := range []string{command, "tab_id"} {
				if !strings.Contains(text, want) {
					t.Errorf("the error does not say %q: %s", want, text)
				}
			}
			if len(router.captured()) != 0 {
				t.Errorf("the router got %v, want nothing: the error must happen at the tool", router.captured())
			}
		})
	}
}

// tab:list takes no tab, so a batch member of that shape without tab_id is
// still a complete member and reaches the extension.
func TestBatchToolAllowsATablessMember(t *testing.T) {
	router := &fakeRouter{script: batchResult(t, "")}
	srv := newBatchServer(t, router, t.TempDir())
	session := newTestClient(t, srv)

	result := callTool(t, session, "batch", map[string]any{
		"commands": []map[string]any{{"command": "tab:list"}},
	})
	if result.IsError {
		t.Fatalf("a tab:list member without tab_id was rejected: %s", resultText(t, result))
	}
	if got := router.captured(); len(got) != 1 {
		t.Errorf("the router saw %d commands, want 1", len(got))
	}
}

// TestBatchTabCommandsMatchManifest pins the Go batch table to the shared
// command manifest. The manifest's tabScoped flag is the declared owner of
// "this command acts on a tab", so a new tab-scoped command cannot drift from
// the Go side silently (ADR-0075).
func TestBatchTabCommandsMatchManifest(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "packages", "shared", "src", "commands.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var manifest struct {
		Commands []struct {
			Name      string `json:"name"`
			TabScoped bool   `json:"tabScoped"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if len(manifest.Commands) == 0 {
		t.Fatal("manifest has no commands")
	}
	fromManifest := map[string]bool{}
	for _, c := range manifest.Commands {
		if c.TabScoped {
			fromManifest[c.Name] = true
		}
	}
	for name := range batchTabCommands {
		if !fromManifest[name] {
			t.Errorf("%s: batchTabCommands marks it tab-scoped, manifest does not", name)
		}
	}
	for name := range fromManifest {
		if !batchTabCommands[name] {
			t.Errorf("%s: manifest marks it tab-scoped, batchTabCommands does not", name)
		}
	}
}
