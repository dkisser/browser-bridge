// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// A batch is one round trip carrying N commands that do not depend on each
// other, executed in order, answered with N results. It travels as an
// ordinary command — same envelope, same route, same response — under the
// name below.
//
// Three parties own three different things, and the split is what keeps the
// budget from having two owners:
//
//   - The control plane validates the batch before anything is dispatched:
//     how many commands it carries, and which commands may be in it. It
//     also owns the trace — one envelope, N command/result pairs.
//   - The extension owns the execution: the order, the per-command policy
//     gate, and the budget as it is spent. Only the extension can run a
//     service-worker command, and only it can tell how long a command took.
//   - The control plane owns the response: a result too large to return is
//     written to a file here, because only this side knows the data
//     directory and only this side can be asked to clean up afterwards.

// BatchCommandName is the command name a batch travels under.
const BatchCommandName = "batch"

// MaxBatchCommands is how many commands one batch may carry.
//
// Twenty is a round number that fits a page of work: read the page, read a
// form, fill it, submit it. Past that the batch stops being one thing an
// agent can hold in mind, and the thing it replaces — twenty calls the
// agent makes one after another — is twenty calls anyway.
//
// The limit is checked at the router, which is the one place both entry
// points converge on, so the MCP tool and the CLI are covered by one check.
const MaxBatchCommands = 20

// DefaultBatchBudgetMs is the total budget a batch gets when the caller
// does not state one.
//
// Opening a page is slow and everything after it is fast, so the window has
// to be able to hold one page load. It is the caller's wait, not a
// per-command allowance, which is why it does not shrink with the number of
// commands in the batch.
const DefaultBatchBudgetMs = 30000

// MinBatchBudgetMs is the budget below which a command is not started at
// all. Dispatching it would spend the last of the window before it could
// report anything.
const MinBatchBudgetMs = 100

// MaxReadResultChars is MAX_READ_RESULT_CHARS in
// packages/shared/src/constants.ts: the presentation limit for one result,
// in UTF-16 code units.
const MaxReadResultChars = 100_000

// BatchesDirName is the directory under $BB_HOME/data that holds the results
// of batches that were too large to return.
const BatchesDirName = "batches"

// BatchTimeoutCode is the error code a command carries when the batch's
// budget ran out while it was still running.
//
// It is a code and not a state because a timeout is a reason a command
// failed, not a different kind of outcome — and because the control plane
// has to be able to tell it apart from an ordinary failure without learning
// a second vocabulary.
const BatchTimeoutCode = "batch_timeout"

// BatchNotStartedCode is the error code recorded for a command that never
// ran because the batch's budget ran out first.
//
// It is not a failure either. The command was never dispatched, so nothing
// about the site was learned from it, and filing it as a failure would put
// a lesson in the card that was never observed.
const BatchNotStartedCode = "not_started"

// ClampBatchBudget is the budget a batch actually gets.
//
// A budget below MinBatchBudgetMs would spend the last of the window before
// the command could report anything, so it is raised to the floor instead of
// honoured. The floor is the same 100ms the timeout_ms schema starts at, so
// a caller cannot tell the two apart by the number that comes back.
func ClampBatchBudget(ms int) int {
	if ms < MinBatchBudgetMs {
		return MinBatchBudgetMs
	}
	return ms
}

// BatchCommandsFrom reads the members of a batch out of a command envelope's
// payload. It returns nil for anything that is not a batch, which is what
// every other command is.
func BatchCommandsFrom(raw json.RawMessage) []BatchCommand {
	var payload struct {
		Command string          `json:"command"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	if payload.Command != BatchCommandName {
		return nil
	}
	var params BatchParams
	if err := json.Unmarshal(payload.Params, &params); err != nil {
		return nil
	}
	return params.Commands
}

// BatchRejection says why a batch may not run, or "" when it may.
//
// The checks are here rather than in the extension because they are about
// the request, not about the browser: a batch that carries more commands
// than the limit is a mistake in the request, and a batch that opens or
// closes a tab is a request whose commands cannot address each other.
func BatchRejection(commands []BatchCommand) string {
	if len(commands) == 0 {
		return "batch has no commands"
	}
	if len(commands) > MaxBatchCommands {
		return fmt.Sprintf("batch has %d commands, limit is %d", len(commands), MaxBatchCommands)
	}
	for i, cmd := range commands {
		var params map[string]json.RawMessage
		if json.Unmarshal(cmd.Params, &params) == nil && (params["recallId"] != nil || params["recall_id"] != nil || params["_observe"] != nil || params["_view"] != nil) {
			return fmt.Sprintf("batch command %d uses read metadata reserved for individual calls", i)
		}
		switch cmd.Command {
		case "tab:new":
			return fmt.Sprintf("batch command %d is tab:new, which is not allowed in a batch: "+
				"the new tab's id is only known after it is created, so later commands in the batch "+
				"cannot address it", i)
		case "tab:close":
			return fmt.Sprintf("batch command %d is tab:close, which is not allowed in a batch: "+
				"Chrome reuses tab ids, so later commands in the batch may hit a different tab", i)
		case BatchCommandName:
			return fmt.Sprintf("batch command %d is itself a batch, which is not allowed: "+
				"the contract has one execution model", i)
		}
	}
	return ""
}

// BatchResponseData is what a batch response carries: one result per member,
// and the counts that let a reader see the shape of the batch without
// reading every result.
//
// The counts are computed here and not by the extension, because this is the
// side that turns an oversized result into a stored one, and so the only
// side that knows which bucket a member ended in.
type BatchResponseData struct {
	BatchSummary
	Results []BatchCommandResult `json:"results"`
}

// FinalizeBatch turns the extension's results into the response the caller
// reads.
//
// A result too large to return is written to a file and reported as
// `stored`, with the path and the size. It is not an error: the command
// succeeded, and telling the caller it failed would have it retry a read
// that already happened — and for a command with side effects, a retry is
// worse than the original cost.
func FinalizeBatch(dataDir, batchID string, results []BatchCommandResult) BatchResponseData {
	out := BatchResponseData{Results: make([]BatchCommandResult, 0, len(results))}
	for _, r := range results {
		if r.State == BatchStateOK {
			size := UTF16Length(string(r.Data))
			if size > MaxReadResultChars {
				path, written, err := WriteBatchResult(dataDir, batchID, r.Index, r.Data)
				if err != nil {
					// The result did not fit and could not be written down.
					// Reporting it as an error is the honest answer: the
					// caller cannot have it, and saying it succeeded would
					// hide that.
					r.State = BatchStateError
					r.ErrCode = "batch_result_too_large"
					r.Message = fmt.Sprintf("result is %d characters, past the %d limit, "+
						"and could not be written to disk: %v", size, MaxReadResultChars, err)
					r.Data = nil
				} else {
					r.State = BatchStateStored
					r.File = path
					r.SizeChars = written
					r.Data = nil
				}
			}
		}
		switch r.State {
		case BatchStateOK:
			out.Completed++
		case BatchStateStored:
			// A stored result is counted as stored and not as completed:
			// the five counts add up to the number of members, so an
			// agent can read the summary line as "what happened to
			// each of the N commands" rather than as two overlapping
			// tallies of the same result.
			out.Stored++
		case BatchStateNotStarted:
			out.NotStarted++
		case BatchStateError:
			if r.ErrCode == BatchTimeoutCode {
				out.TimedOut++
			} else {
				out.Errored++
			}
		default:
			out.Errored++
		}
		out.Results = append(out.Results, r)
	}
	return out
}

// BatchResultPath is where one member's oversized result is written.
//
// The batch id is the envelope id, so a retried batch overwrites its own
// earlier files instead of accumulating a second copy of the same work.
func BatchResultPath(dataDir, batchID string, index int) string {
	return filepath.Join(dataDir, BatchesDirName, fmt.Sprintf("%s-%d.json", batchID, index))
}

// WriteBatchResult writes one member's result into the batches directory and
// returns the path and the size in UTF-16 code units.
//
// The file mode is 0600 and the directory 0700 because a batch result can be
// a whole page of the user's content, and the data directory is the user's
// own (ADR-0017).
func WriteBatchResult(dataDir, batchID string, index int, data json.RawMessage) (string, int, error) {
	if err := requireDataDir(dataDir); err != nil {
		return "", 0, err
	}
	// The id is a path fragment, so it is checked before it is used as one.
	// The router rejects a batch whose envelope id could not be a file name
	// (the id names the file this write lands in), so this is the second of
	// two checks rather than the only one.
	if !isBatchID(batchID) {
		return "", 0, fmt.Errorf("%q is not a batch id", batchID)
	}
	dir := filepath.Join(dataDir, BatchesDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	path := BatchResultPath(dataDir, batchID, index)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", 0, err
	}
	return path, UTF16Length(string(data)), nil
}

// BatchFile is one batch's result files, as the listing reports them.
type BatchFile struct {
	// ID is the batch's envelope id — the prefix its files share.
	ID string `json:"id"`
	// Files is how many results the batch wrote down.
	Files int `json:"files"`
	// Bytes is the total size on disk.
	Bytes int64 `json:"bytes"`
	// ModifiedAtMs is when the newest of its files was written.
	ModifiedAtMs int64 `json:"modifiedAtMs"`
}

// ListBatchFiles reports the batch result files on disk, newest first.
//
// The files are named `<batchId>-<index>.json`, and the batch id is a UUID,
// so the id is everything before the last dash. Reading it that way means a
// file written by an older version with a different naming scheme is simply
// not counted rather than being misread as a batch of its own.
func ListBatchFiles(dataDir string) ([]BatchFile, error) {
	if err := requireDataDir(dataDir); err != nil {
		return nil, err
	}
	dir := filepath.Join(dataDir, BatchesDirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	byID := map[string]*BatchFile{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		base := strings.TrimSuffix(entry.Name(), ".json")
		cut := strings.LastIndex(base, "-")
		if cut <= 0 {
			continue
		}
		id := base[:cut]
		info, err := entry.Info()
		if err != nil {
			continue
		}
		file, ok := byID[id]
		if !ok {
			file = &BatchFile{ID: id}
			byID[id] = file
		}
		file.Files++
		file.Bytes += info.Size()
		if modified := info.ModTime().UnixMilli(); modified > file.ModifiedAtMs {
			file.ModifiedAtMs = modified
		}
	}
	out := make([]BatchFile, 0, len(byID))
	for _, file := range byID {
		out = append(out, *file)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModifiedAtMs != out[j].ModifiedAtMs {
			return out[i].ModifiedAtMs > out[j].ModifiedAtMs
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// RemoveBatchFiles deletes one batch's result files and reports how many
// files and bytes went.
//
// The id is checked before it is used as a path fragment: a batch id is a
// UUID, so anything else is not one, and a name carrying a separator would
// reach outside the batches directory.
func RemoveBatchFiles(dataDir, batchID string) (int, int64, error) {
	if err := requireDataDir(dataDir); err != nil {
		return 0, 0, err
	}
	if !isBatchID(batchID) {
		return 0, 0, fmt.Errorf("%q is not a batch id", batchID)
	}
	dir := filepath.Join(dataDir, BatchesDirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	prefix := batchID + "-"
	files := 0
	var bytes int64
	for _, entry := range entries {
		// The prefix and the suffix together: a batch's files are
		// `<id>-<index>.json`, and matching the prefix alone would
		// take a file that is not one of them.
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err == nil {
			bytes += info.Size()
		}
		if err := os.Remove(path); err != nil {
			return files, bytes, err
		}
		files++
	}
	return files, bytes, nil
}

// RemoveAllBatchFiles deletes every batch result file and reports how many
// files and bytes went.
//
// It removes only the batch result files. The rest of the data directory —
// the cards, the guides, the routines, the trace — belongs to the learning
// store and to the user, and a request to clean up the batch results is not
// a request to clean up anything else.
func RemoveAllBatchFiles(dataDir string) (int, int64, error) {
	if err := requireDataDir(dataDir); err != nil {
		return 0, 0, err
	}
	dir := filepath.Join(dataDir, BatchesDirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	files := 0
	var bytes int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if info, err := entry.Info(); err == nil {
			bytes += info.Size()
		}
		if err := os.Remove(path); err != nil {
			return files, bytes, err
		}
		files++
	}
	return files, bytes, nil
}

// requireDataDir refuses an empty data directory.
//
// With an empty one, filepath.Join("", "batches") is the relative path
// "batches" — so a cleanup would delete files in the daemon's working
// directory instead of the user's data directory. A daemon that does not
// know where its data lives has to say so rather than act somewhere else.
func requireDataDir(dataDir string) error {
	if dataDir == "" {
		return fmt.Errorf("no data directory configured")
	}
	return nil
}

// isBatchID reports whether s could be a batch id: letters, digits and
// dashes, and nothing else.
//
// The check is what keeps a caller-supplied id from escaping the batches
// directory. It is not a security boundary on its own — the file names are
// read from the directory and matched by prefix — but a name that could
// carry a separator has no business being one.
func isBatchID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-':
		default:
			return false
		}
	}
	return true
}

// FormatBatchResults renders a batch result the way an agent reads it: a
// small heading per command, that command's own result under it, and a
// closing line that says what the batch added up to.
//
// It lives here, rather than in either of the two surfaces that show it,
// because the MCP tool and the CLI render the same payload and a second
// copy of this format would drift from the first — and the two agents
// reading them would see the same batch described two different ways.
//
// Every string here is ASCII English, like every other string this project
// hands to an agent.
func FormatBatchResults(data BatchResponseData) string {
	var b strings.Builder
	for i, r := range data.Results {
		b.WriteString(batchHeading(i, r))
		b.WriteString("\n")
		switch r.State {
		case BatchStateOK:
			text, err := IndentJSON(r.Data, "{}")
			if err != nil {
				// A result that is not valid JSON is not a result this
				// renderer can improve on. Showing it raw is still better
				// than dropping it.
				text = string(r.Data)
			}
			b.WriteString(indentLines(text, "  "))
		case BatchStateStored:
			fmt.Fprintf(&b, "  Result is %s, past the %s limit for one response.\n",
				humanChars(r.SizeChars), humanChars(MaxReadResultChars))
			fmt.Fprintf(&b, "  Full content: %s\n", r.File)
			b.WriteString("  You can also re-read this one with a narrower selector.")
		case BatchStateError:
			if r.ErrCode == BatchTimeoutCode {
				b.WriteString("  " + r.Message)
			} else {
				fmt.Fprintf(&b, "  %s: %s", r.ErrCode, r.Message)
			}
		case BatchStateNotStarted:
			b.WriteString("  Not started: the batch ran out of budget first.")
		default:
			// A state this renderer does not know is a state the control
			// plane could not read. FinalizeBatch counts it as a failure,
			// so it is rendered as one here too rather than as a heading
			// with no outcome under it.
			fmt.Fprintf(&b, "  %s: %s\n", r.State, r.Message)
		}
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "Batch summary: %d ok | %d failed | %d timed out | %d not started | %d stored",
		data.Completed, data.Errored, data.TimedOut, data.NotStarted, data.Stored)
	return b.String()
}

// batchHeading is the small title above one command's result: its number,
// the command, the tab it ran on, and how it ended.
func batchHeading(index int, r BatchCommandResult) string {
	heading := fmt.Sprintf("[%d] %s", index+1, r.Command)
	if r.TabID > 0 {
		heading += fmt.Sprintf(" (tab %d)", r.TabID)
	}
	switch r.State {
	case BatchStateOK:
		heading += " -> ok"
	case BatchStateStored:
		heading += " -> too large, saved to a file"
	case BatchStateError:
		if r.ErrCode == BatchTimeoutCode {
			heading += " -> failed: batch timeout"
		} else {
			heading += " -> failed: " + r.ErrCode
		}
	case BatchStateNotStarted:
		heading += " -> not started"
	default:
		heading += " -> failed: " + r.State
	}
	return heading
}

// indentLines prefixes every line of text with prefix.
func indentLines(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

// humanChars renders a character count the way the limit is quoted: in
// thousands once it is past a thousand, because "143000 characters" is
// harder to compare against a limit than "143K".
func humanChars(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return strconv.Itoa(n/1000) + "K"
}
