// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The batch's own rules: what may be in it, how its results are counted,
// where an oversized result goes, and what the agent is shown.
//
// The four states and the one error code are the contract (ADR-0045). The
// counts are a summary of them, and the summary has to add up: an agent
// reading "1 ok | 1 failed | 1 timed out | 1 not started | 1 stored" for a
// batch of five commands must not have to guess which command landed in
// which bucket.

// batchMembers is a batch of the given command names, with no params.
func batchMembers(names ...string) []BatchCommand {
	out := make([]BatchCommand, 0, len(names))
	for _, name := range names {
		out = append(out, BatchCommand{Command: name})
	}
	return out
}

func TestBatchRejection(t *testing.T) {
	tests := []struct {
		name     string
		commands []BatchCommand
		want     string
	}{
		{"empty", nil, "batch has no commands"},
		{"over the limit", make([]BatchCommand, MaxBatchCommands+1), "limit is 20"},
		{"tab:new", batchMembers("navigate", "tab:new"), "is tab:new"},
		{"tab:close", batchMembers("tab:close"), "is tab:close"},
		{"nested", batchMembers("batch"), "itself a batch"},
		{"allowed", batchMembers("navigate", "snapshot", "click"), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BatchRejection(tc.commands)
			if tc.want == "" {
				if got != "" {
					t.Fatalf("BatchRejection = %q, want no rejection", got)
				}
				return
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("BatchRejection = %q, want it to mention %q", got, tc.want)
			}
		})
	}
}

// The number of commands is checked before the names, so a batch that is
// both too long and carries a forbidden command is reported for the count.
// Reporting the count first is deliberate: it is the fact the caller has to
// change, and the forbidden command is reported too, one batch later.
func TestBatchRejectionReportsTheCountFirst(t *testing.T) {
	commands := batchMembers("tab:new")
	commands = append(commands, make([]BatchCommand, MaxBatchCommands)...)
	got := BatchRejection(commands)
	if !strings.Contains(got, "limit is 20") {
		t.Fatalf("BatchRejection = %q, want the count reported", got)
	}
}

func TestBatchCommandsFromReadsTheMembersOfABatch(t *testing.T) {
	payload := json.RawMessage(`{"command":"batch","params":{"budgetMs":30000,"commands":[` +
		`{"command":"navigate","tabId":7,"params":{"url":"https://a.test/"}},` +
		`{"command":"snapshot","tabId":7,"params":{"filter":"interactive"}}]}}`)

	members := BatchCommandsFrom(payload)
	if len(members) != 2 {
		t.Fatalf("members = %d, want 2", len(members))
	}
	if members[0].Command != "navigate" || members[0].TabID != 7 {
		t.Errorf("member 0 = %+v, want navigate on tab 7", members[0])
	}
	if !strings.Contains(string(members[0].Params), "https://a.test/") {
		t.Errorf("member 0 params = %s, want the url", members[0].Params)
	}
	if members[1].Command != "snapshot" {
		t.Errorf("member 1 = %q, want snapshot", members[1].Command)
	}

	// Everything that is not a batch is not a batch.
	for _, other := range []string{
		`{"command":"navigate","params":{}}`,
		`not json`,
		`{"command":"batch","params":{"commands":"nope"}}`,
		`{"command":"batch"}`,
	} {
		if members := BatchCommandsFrom(json.RawMessage(other)); members != nil {
			t.Errorf("BatchCommandsFrom(%s) = %v, want nil", other, members)
		}
	}
}

// The five counts are five buckets of the same batch, so they add up to the
// number of members. A result that was stored counts as stored and not also
// as completed: it succeeded, but it did not come back in the response, and
// counting it twice would make the summary line describe more commands than
// the batch carried.
func TestFinalizeBatchCountsEveryMemberOnce(t *testing.T) {
	dir := t.TempDir()
	results := []BatchCommandResult{
		{Index: 0, Command: "navigate", TabID: 7, State: BatchStateOK, Data: json.RawMessage(`{"url":"https://a.test/"}`)},
		{Index: 1, Command: "click", TabID: 7, State: BatchStateError, ErrCode: "selector_not_found", Message: "no match"},
		{Index: 2, Command: "type", TabID: 7, State: BatchStateError, ErrCode: BatchTimeoutCode, Message: "batch timed out"},
		{Index: 3, Command: "snapshot", TabID: 7, State: BatchStateNotStarted},
	}

	data := FinalizeBatch(dir, "batch-1", results)

	if data.Completed != 1 {
		t.Errorf("completed = %d, want 1", data.Completed)
	}
	if data.Errored != 1 {
		t.Errorf("errored = %d, want 1", data.Errored)
	}
	if data.TimedOut != 1 {
		t.Errorf("timedOut = %d, want 1", data.TimedOut)
	}
	if data.NotStarted != 1 {
		t.Errorf("notStarted = %d, want 1", data.NotStarted)
	}
	if data.Stored != 0 {
		t.Errorf("stored = %d, want 0", data.Stored)
	}
	total := data.Completed + data.Errored + data.TimedOut + data.NotStarted + data.Stored
	if total != len(results) {
		t.Errorf("counts add up to %d, want the %d members", total, len(results))
	}
	if len(data.Results) != len(results) {
		t.Fatalf("results = %d, want %d", len(data.Results), len(results))
	}
}

// A result too large to return is written to a file and reported as stored.
// It is not an error: the command succeeded, and telling the caller it
// failed would have it retry a read that already happened.
func TestFinalizeBatchStoresAnOversizedResult(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("x", MaxReadResultChars+1)
	results := []BatchCommandResult{
		{Index: 0, Command: "gethtml", TabID: 7, State: BatchStateOK, Data: json.RawMessage(`"` + big + `"`)},
	}

	data := FinalizeBatch(dir, "batch-1", results)

	stored := data.Results[0]
	if stored.State != BatchStateStored {
		t.Fatalf("state = %q, want %q", stored.State, BatchStateStored)
	}
	if stored.File == "" {
		t.Fatal("stored result carries no file path")
	}
	if stored.SizeChars != UTF16Length(string(results[0].Data)) {
		t.Errorf("sizeChars = %d, want %d", stored.SizeChars, UTF16Length(string(results[0].Data)))
	}
	if stored.Data != nil {
		t.Errorf("data = %s, want it dropped from the response", stored.Data)
	}
	if data.Stored != 1 {
		t.Errorf("stored = %d, want 1", data.Stored)
	}
	if data.Completed != 0 {
		t.Errorf("completed = %d, want 0: a stored result is not also a completed one", data.Completed)
	}
	content, err := os.ReadFile(stored.File)
	if err != nil {
		t.Fatalf("read stored result: %v", err)
	}
	if string(content) != string(results[0].Data) {
		t.Errorf("stored content = %d bytes, want %d", len(content), len(results[0].Data))
	}
}

// A result that did not fit and could not be written down is reported as a
// failure. Saying it succeeded would hide that the caller cannot have it.
func TestFinalizeBatchReportsAnUnwritableResult(t *testing.T) {
	dir := t.TempDir()
	// A file where the batches directory should be: the write cannot land.
	if err := os.WriteFile(filepath.Join(dir, BatchesDirName), []byte("x"), 0o600); err != nil {
		t.Fatalf("seed blocker file: %v", err)
	}
	big := strings.Repeat("x", MaxReadResultChars+1)
	results := []BatchCommandResult{
		{Index: 0, Command: "gethtml", TabID: 7, State: BatchStateOK, Data: json.RawMessage(`"` + big + `"`)},
	}

	data := FinalizeBatch(dir, "batch-1", results)

	failed := data.Results[0]
	if failed.State != BatchStateError {
		t.Fatalf("state = %q, want %q", failed.State, BatchStateError)
	}
	if failed.ErrCode != "batch_result_too_large" {
		t.Errorf("errCode = %q, want batch_result_too_large", failed.ErrCode)
	}
	if failed.Data != nil {
		t.Errorf("data = %s, want it dropped", failed.Data)
	}
	if data.Errored != 1 {
		t.Errorf("errored = %d, want 1", data.Errored)
	}
}

func TestWriteBatchResultWritesAPrivateFile(t *testing.T) {
	dir := t.TempDir()
	raw := json.RawMessage(`{"html":"<p>hi</p>"}`)

	path, size, err := WriteBatchResult(dir, "abc-123", 2, raw)
	if err != nil {
		t.Fatalf("WriteBatchResult: %v", err)
	}
	if want := filepath.Join(dir, BatchesDirName, "abc-123-2.json"); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	if size != UTF16Length(string(raw)) {
		t.Errorf("size = %d, want %d", size, UTF16Length(string(raw)))
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat result: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("file mode = %o, want 600: a batch result is the user's own page content", perm)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat batches dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("directory mode = %o, want 700", perm)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read result: %v", err)
	}
	if string(content) != string(raw) {
		t.Errorf("content = %s, want %s", content, raw)
	}
}

// The id is a path fragment, so a name that could carry a separator never
// reaches the filesystem.
func TestWriteBatchResultRejectsAnIDThatIsAPath(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"../escape", "a/b", "", ".."} {
		if _, _, err := WriteBatchResult(dir, id, 0, json.RawMessage(`{}`)); err == nil {
			t.Errorf("WriteBatchResult(%q) = nil error, want a rejection", id)
		}
	}
}

func TestListBatchFilesGroupsByBatch(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := WriteBatchResult(dir, "batch-a", 0, json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteBatchResult(dir, "batch-a", 1, json.RawMessage(`{"b":2}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteBatchResult(dir, "batch-b", 0, json.RawMessage(`{"c":3}`)); err != nil {
		t.Fatal(err)
	}

	files, err := ListBatchFiles(dir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("batches = %d, want 2: %+v", len(files), files)
	}
	byID := map[string]BatchFile{}
	for _, f := range files {
		byID[f.ID] = f
	}
	if got := byID["batch-a"].Files; got != 2 {
		t.Errorf("batch-a files = %d, want 2", got)
	}
	if got := byID["batch-b"].Files; got != 1 {
		t.Errorf("batch-b files = %d, want 1", got)
	}
	if byID["batch-a"].Bytes == 0 || byID["batch-b"].Bytes == 0 {
		t.Errorf("bytes = %+v, want a non-zero size for each batch", byID)
	}
	if byID["batch-a"].ModifiedAtMs == 0 {
		t.Error("modifiedAtMs = 0, want the write time")
	}
}

// The newest batch is first: the one an agent is most likely to be looking
// at is the one it just ran.
func TestListBatchFilesReportsTheNewestBatchFirst(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := WriteBatchResult(dir, "batch-old", 0, json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteBatchResult(dir, "batch-new", 0, json.RawMessage(`{"b":2}`)); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, BatchesDirName, "batch-old-0.json")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatalf("age the old batch: %v", err)
	}

	files, err := ListBatchFiles(dir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("batches = %d, want 2", len(files))
	}
	if files[0].ID != "batch-new" {
		t.Errorf("first = %q, want batch-new", files[0].ID)
	}
}

func TestListBatchFilesOnAnEmptyDirectory(t *testing.T) {
	files, err := ListBatchFiles(t.TempDir())
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(files) != 0 {
		t.Errorf("batches = %+v, want none", files)
	}
}

func TestRemoveBatchFilesRemovesOnlyThatBatch(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := WriteBatchResult(dir, "batch-a", 0, json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteBatchResult(dir, "batch-a", 1, json.RawMessage(`{"b":2}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteBatchResult(dir, "batch-b", 0, json.RawMessage(`{"c":3}`)); err != nil {
		t.Fatal(err)
	}

	files, bytes, err := RemoveBatchFiles(dir, "batch-a")
	if err != nil {
		t.Fatalf("RemoveBatchFiles: %v", err)
	}
	if files != 2 {
		t.Errorf("files = %d, want 2", files)
	}
	if bytes == 0 {
		t.Error("bytes = 0, want the freed size")
	}

	remaining, err := ListBatchFiles(dir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != "batch-b" {
		t.Errorf("remaining = %+v, want only batch-b", remaining)
	}
}

func TestRemoveBatchFilesRejectsAPathLikeID(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := WriteBatchResult(dir, "batch-a", 0, json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"../escape", "a/b", ""} {
		if _, _, err := RemoveBatchFiles(dir, id); err == nil {
			t.Errorf("RemoveBatchFiles(%q) = nil error, want a rejection", id)
		}
	}
	files, err := ListBatchFiles(dir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(files) != 1 {
		t.Errorf("batches = %+v, want the batch to still be there", files)
	}
}

// A cleanup request is a request about the batch results and nothing else.
// The site cards, the guides and the routines live beside them in the same
// data directory, and they are not what was asked about.
func TestRemoveAllBatchFilesLeavesTheRestOfTheDirectoryAlone(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := WriteBatchResult(dir, "batch-a", 0, json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := WriteBatchResult(dir, "batch-b", 0, json.RawMessage(`{"b":2}`)); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, BatchesDirName, "notes.txt")
	if err := os.WriteFile(other, []byte("keep me"), 0o600); err != nil {
		t.Fatalf("seed a foreign file: %v", err)
	}

	files, _, err := RemoveAllBatchFiles(dir)
	if err != nil {
		t.Fatalf("RemoveAllBatchFiles: %v", err)
	}
	if files != 2 {
		t.Errorf("files = %d, want 2", files)
	}
	remaining, err := ListBatchFiles(dir)
	if err != nil {
		t.Fatalf("ListBatchFiles: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("remaining = %+v, want none", remaining)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("the foreign file was removed: %v", err)
	}
}

func TestFormatBatchResultsRendersEveryState(t *testing.T) {
	data := BatchResponseData{
		BatchSummary: BatchSummary{Completed: 1, Errored: 1, TimedOut: 1, NotStarted: 1, Stored: 1},
		Results: []BatchCommandResult{
			{Index: 0, Command: "navigate", TabID: 7, State: BatchStateOK, Data: json.RawMessage(`{"url":"https://a.test/"}`)},
			{Index: 1, Command: "click", TabID: 7, State: BatchStateError, ErrCode: "selector_not_found", Message: "no match"},
			{Index: 2, Command: "type", TabID: 7, State: BatchStateError, ErrCode: BatchTimeoutCode, Message: "batch timed out"},
			{Index: 3, Command: "snapshot", TabID: 7, State: BatchStateNotStarted},
			{Index: 4, Command: "gethtml", TabID: 7, State: BatchStateStored, File: "/tmp/batch-1-4.json", SizeChars: 143000},
		},
	}

	text := FormatBatchResults(data)

	for _, want := range []string{
		"[1] navigate (tab 7) -> ok",
		`"url": "https://a.test/"`,
		"[2] click (tab 7) -> failed: selector_not_found",
		"selector_not_found: no match",
		"[3] type (tab 7) -> failed: batch timeout",
		"batch timed out",
		"[4] snapshot (tab 7) -> not started",
		"Not started",
		"[5] gethtml (tab 7) -> too large, saved to a file",
		"143K",
		"/tmp/batch-1-4.json",
		"Batch summary: 1 ok | 1 failed | 1 timed out | 1 not started | 1 stored",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered batch is missing %q:\n%s", want, text)
		}
	}
}

// The timeout message is the only thing that tells an agent whether
// retrying is safe, so it is rendered as the command left it rather than
// being prefixed with an error code the agent would have to decode.
func TestFormatBatchResultsRendersTheTimeoutMessageVerbatim(t *testing.T) {
	message := "batch timed out; this command may already have taken effect " +
		"(the click may have gone through, a type may have been entered). " +
		"Confirm the page state before retrying."
	data := BatchResponseData{
		Results: []BatchCommandResult{
			{Index: 0, Command: "click", TabID: 7, State: BatchStateError, ErrCode: BatchTimeoutCode, Message: message},
		},
	}

	text := FormatBatchResults(data)
	if !strings.Contains(text, message) {
		t.Errorf("rendered batch is missing the timeout message:\n%s", text)
	}
	if strings.Contains(text, BatchTimeoutCode+":") {
		t.Errorf("the timeout message was prefixed with its code:\n%s", text)
	}
}

func TestClampBatchBudget(t *testing.T) {
	tests := []struct {
		in   int
		want int
	}{
		{0, MinBatchBudgetMs},
		{-5, MinBatchBudgetMs},
		{MinBatchBudgetMs - 1, MinBatchBudgetMs},
		{MinBatchBudgetMs, MinBatchBudgetMs},
		{30000, 30000},
	}
	for _, tc := range tests {
		if got := ClampBatchBudget(tc.in); got != tc.want {
			t.Errorf("ClampBatchBudget(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestIsBatchID(t *testing.T) {
	valid := []string{"abc-123", "b-6e3ea4a5", "A1", "2f1c8e30-1b2c-4d5e-8f90-0123456789ab"}
	for _, id := range valid {
		if !isBatchID(id) {
			t.Errorf("isBatchID(%q) = false, want true", id)
		}
	}
	invalid := []string{"", "../escape", "a/b", "a\\b", "a.b", "a b", strings.Repeat("a", 129)}
	for _, id := range invalid {
		if isBatchID(id) {
			t.Errorf("isBatchID(%q) = true, want false", id)
		}
	}
}

// A daemon that does not know where its data lives has to say so rather
// than act somewhere else: with an empty data directory the batches path
// is the relative path "batches", so a cleanup would delete files in the
// daemon's working directory.
func TestBatchFileOperationsRefuseAnEmptyDataDirectory(t *testing.T) {
	if _, _, err := WriteBatchResult("", "batch-a", 0, json.RawMessage(`{}`)); err == nil {
		t.Error("WriteBatchResult with no data directory = nil error, want a refusal")
	}
	if _, err := ListBatchFiles(""); err == nil {
		t.Error("ListBatchFiles with no data directory = nil error, want a refusal")
	}
	if _, _, err := RemoveBatchFiles("", "batch-a"); err == nil {
		t.Error("RemoveBatchFiles with no data directory = nil error, want a refusal")
	}
	if _, _, err := RemoveAllBatchFiles(""); err == nil {
		t.Error("RemoveAllBatchFiles with no data directory = nil error, want a refusal")
	}
}

// A batch's files are `<id>-<index>.json`. Matching the prefix alone would
// take a file that is not one of them, and the two removal paths have to
// agree about what a batch's files are.
func TestRemoveBatchFilesOnlyRemovesTheBatchsOwnFiles(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := WriteBatchResult(dir, "batch-a", 0, json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, BatchesDirName, "batch-a-notes.txt")
	if err := os.WriteFile(other, []byte("not a batch result"), 0o600); err != nil {
		t.Fatalf("seed a foreign file: %v", err)
	}

	files, _, err := RemoveBatchFiles(dir, "batch-a")
	if err != nil {
		t.Fatalf("RemoveBatchFiles: %v", err)
	}
	if files != 1 {
		t.Errorf("files = %d, want 1: only the .json file is a batch result", files)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("the foreign file was removed: %v", err)
	}
}

// A state the renderer does not know is a state the control plane could
// not read. FinalizeBatch counts it as a failure, so it has to be rendered
// as one too — a heading with no outcome under it would read as "nothing
// happened".
func TestFormatBatchResultsRendersAnUnknownState(t *testing.T) {
	data := BatchResponseData{
		BatchSummary: BatchSummary{Errored: 1},
		Results: []BatchCommandResult{
			{Index: 0, Command: "click", TabID: 7, State: "something_new", Message: "no idea"},
		},
	}

	text := FormatBatchResults(data)
	for _, want := range []string{
		"[1] click (tab 7) -> failed: something_new",
		"something_new: no idea",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered batch is missing %q:\n%s", want, text)
		}
	}
}
