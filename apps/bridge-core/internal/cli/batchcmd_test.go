// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"browser-bridge/internal/core"
)

// The batch commands: `bridge batch` runs a batch, `bridge batches` manages
// the result files a batch leaves behind.
//
// The two halves have different risks. `bridge batch` has to put the caller's
// JSON on the wire in the shape the extension reads, and it has to give the
// batch a budget the caller did not have to think about. `bridge batches`
// deletes files, so what it refuses to delete matters as much as what it
// deletes.

// batchHome points the CLI at a throwaway home and returns the data
// directory the batch files live in.
func batchHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("BB_HOME", home)
	return filepath.Join(home, core.DataDirName)
}

// seedBatchFiles writes batch result files and returns the directory.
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

// captureBatchParams serves one batch command and reports the params it was
// sent, so a test can assert what the CLI put on the wire.
func captureBatchParams(t *testing.T) (string, <-chan error, <-chan map[string]any) {
	t.Helper()
	params := make(chan map[string]any, 1)
	url, done := fakeBridge(t, func(conn *websocket.Conn) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		env, err := core.Decode(string(data))
		if err != nil {
			return err
		}
		var payload core.CommandPayload
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			return err
		}
		params <- payload.Params
		return respond(conn, env.ID, `{"status":"ok","data":{"results":[]}}`)
	})
	return url, done, params
}

func TestBatchCommandSendsTheBatchOnTheWire(t *testing.T) {
	wantParams := map[string]any{
		"budgetMs": float64(30000),
		"commands": []any{
			map[string]any{
				"command": "navigate",
				"tabId":   float64(123),
				"params":  map[string]any{"url": "https://a.test/"},
			},
			map[string]any{
				"command": "snapshot",
				"tabId":   float64(123),
				"params":  map[string]any{"filter": "interactive"},
			},
		},
	}
	url, done := fakeBridge(t, serveCommand(core.BatchCommandName, 0, wantParams,
		`{"status":"ok","data":{"completed":2,"errored":0,"timedOut":0,"notStarted":0,"stored":0,"results":[`+
			`{"index":0,"command":"navigate","tabId":123,"state":"ok","data":{"url":"https://a.test/"}},`+
			`{"index":1,"command":"snapshot","tabId":123,"state":"ok","data":{"snapshot":"a"}}]}}`))

	stdout, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "batch",
		`[{"command":"navigate","tabId":123,"params":{"url":"https://a.test/"}},`+
			`{"command":"snapshot","tabId":123,"params":{"filter":"interactive"}}]`)
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	for _, want := range []string{
		"[1] navigate (tab 123) -> ok",
		"[2] snapshot (tab 123) -> ok",
		"Batch summary: 2 ok | 0 failed | 0 timed out | 0 not started | 0 stored",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the rendered batch is missing %q:\n%s", want, stdout)
		}
	}
	requireServed(t, done)
}

// The budget is 30 seconds unless the caller says otherwise, because the
// global default is 10 — shorter than a page load, so a batch that opens a
// page would be cut off before the page opened.
func TestBatchCommandUsesItsOwnDefaultBudget(t *testing.T) {
	url, done, captured := captureBatchParams(t)

	_, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "batch",
		`[{"command":"snapshot","tabId":123}]`)
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	params := <-captured
	if budget := params["budgetMs"]; budget != float64(30000) {
		t.Errorf("budgetMs = %v, want 30000", budget)
	}
	requireServed(t, done)
}

// An explicit --timeout is the batch's budget, and it is clamped to the
// floor: a budget of zero would spend the window before the batch could
// report anything.
func TestBatchCommandHonoursAnExplicitTimeout(t *testing.T) {
	url, done, captured := captureBatchParams(t)

	_, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "--timeout", "5000", "batch",
		`[{"command":"snapshot","tabId":123}]`)
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	params := <-captured
	if budget := params["budgetMs"]; budget != float64(5000) {
		t.Errorf("budgetMs = %v, want 5000", budget)
	}
	requireServed(t, done)
}

func TestBatchCommandClampsATooSmallTimeout(t *testing.T) {
	url, done, captured := captureBatchParams(t)

	_, stderr, err := runCLI(t, "--server", url, "--browser", "b-1", "--timeout", "1", "batch",
		`[{"command":"snapshot","tabId":123}]`)
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	params := <-captured
	if budget := params["budgetMs"]; budget != float64(core.MinBatchBudgetMs) {
		t.Errorf("budgetMs = %v, want %d", budget, core.MinBatchBudgetMs)
	}
	requireServed(t, done)
}

func TestBatchCommandRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		arg  string
		want string
	}{
		{"not json", "not json", "decode batch commands"},
		{"empty", "[]", "at least one command"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, err := runCLI(t, "--browser", "b-1", "batch", tc.arg)
			if err == nil {
				t.Fatal("the batch was accepted")
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("stderr = %q, want it to mention %q", stderr, tc.want)
			}
		})
	}
}

func TestBatchesListSaysThereAreNone(t *testing.T) {
	batchHome(t)
	stdout, stderr, err := runCLI(t, "batches", "ls")
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "No batch result files yet.") {
		t.Errorf("stdout = %q, want the empty answer", stdout)
	}
}

func TestBatchesListReportsEachBatch(t *testing.T) {
	dataDir := batchHome(t)
	seedBatchFiles(t, dataDir)

	stdout, stderr, err := runCLI(t, "batches", "ls")
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	for _, want := range []string{"batch-a", "2 files", "batch-b", "1 file"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want it to mention %q", stdout, want)
		}
	}
}

func TestBatchesRemoveDeletesOneBatch(t *testing.T) {
	dataDir := batchHome(t)
	seedBatchFiles(t, dataDir)

	stdout, stderr, err := runCLI(t, "batches", "rm", "batch-a")
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "Removed 2 files") {
		t.Errorf("stdout = %q, want the removed count", stdout)
	}
	if _, err := os.Stat(filepath.Join(dataDir, core.BatchesDirName, "batch-a-0.json")); !os.IsNotExist(err) {
		t.Errorf("batch-a's file is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, core.BatchesDirName, "batch-b-0.json")); err != nil {
		t.Errorf("batch-b's file was removed: %v", err)
	}
}

func TestBatchesRemoveAllDeletesEveryBatch(t *testing.T) {
	dataDir := batchHome(t)
	seedBatchFiles(t, dataDir)

	stdout, stderr, err := runCLI(t, "batches", "rm", "--all")
	if err != nil {
		t.Fatalf("Execute: %v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "Removed 3 files") {
		t.Errorf("stdout = %q, want the removed count", stdout)
	}
	remaining, err := core.ListBatchFiles(dataDir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("remaining = %+v, want none", remaining)
	}
}

// The id is a path fragment, so a name that could carry a separator never
// reaches the filesystem.
func TestBatchesRemoveRefusesAPathLikeID(t *testing.T) {
	dataDir := batchHome(t)
	seedBatchFiles(t, dataDir)

	_, stderr, err := runCLI(t, "batches", "rm", "../escape")
	if err == nil {
		t.Fatal("the path-like id was accepted")
	}
	if !strings.Contains(stderr, "not a batch id") {
		t.Errorf("stderr = %q, want the refusal", stderr)
	}
	files, err := core.ListBatchFiles(dataDir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(files) != 2 {
		t.Errorf("batches = %+v, want the files still there", files)
	}
}

func TestBatchesRemoveNeedsToKnowWhatToRemove(t *testing.T) {
	batchHome(t)
	_, stderr, err := runCLI(t, "batches", "rm")
	if err == nil {
		t.Fatal("the command was accepted with nothing to remove")
	}
	if !strings.Contains(stderr, "--all") {
		t.Errorf("stderr = %q, want it to say what is missing", stderr)
	}
}

func TestBatchesRemoveRefusesBothAnIDAndAll(t *testing.T) {
	batchHome(t)
	_, stderr, err := runCLI(t, "batches", "rm", "batch-a", "--all")
	if err == nil {
		t.Fatal("both were accepted")
	}
	if !strings.Contains(stderr, "not both") {
		t.Errorf("stderr = %q, want the refusal", stderr)
	}
}
