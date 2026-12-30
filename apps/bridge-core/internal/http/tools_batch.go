// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"browser-bridge/internal/core"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The batch tool, and the tool that cleans up after it.
//
// A batch is one round trip carrying N commands that do not depend on each
// other, executed in order, answered with one result per command. It exists
// to cut the number of agent turns a task takes: the bridge is about one
// percent of an agent task's wall clock, so the only thing worth optimizing
// is how many times the agent has to be called back.

// batchDescription is the tool description. It carries the discovery guidance
// ADR-0003 says belongs here: this is a tool an agent has to remember to
// reach for, so the moment to use it is the description.
const batchDescription = "Run several browser commands in one round trip. " +
	"Give it the commands that do not depend on each other — open a page and observe it, " +
	"for example — and they run in order under one budget and come back as one result per " +
	"command, each under its own heading. " +
	"Use it when every command's arguments are known before the first one runs: if a later " +
	"command needs something an earlier one returns, those have to be separate calls. " +
	"At most 20 commands, and tab:new and tab:close are not allowed inside a batch — a new " +
	"tab's id is only known after it is created, and Chrome reuses tab ids. " +
	"Each member's params are that command's own parameters as the wire spells them: " +
	"navigate takes url; click, gettext, gethtml and hover take selector; type takes selector " +
	"and text; select takes selector and value; snapshot takes filter and max_chars; " +
	"wait:element takes selector and timeout. DOM actions and all Ref accesses require params.documentId from the original snapshot. After navigation observe first, then act in a later batch. " +
	"The whole batch shares one budget (30s by default), so a slow first command leaves less " +
	"for the ones after it."

// batchCleanupDescription is the tool description for the cleanup tool.
//
// It is a daemon-local tool in the shape of memory_list and memory_show: it
// reads and writes the data directory, and it does not touch the browser.
const batchCleanupDescription = "List or delete the batch result files on disk. " +
	"A batch whose result was too large to return is written to a file under the data " +
	"directory, and the files are not removed automatically — they stay until they are asked " +
	"for. Call this with no arguments to list them, with batch_id to delete one batch, " +
	"or with all=true to delete every one of them. " +
	"Only the batch result files are touched: the site cards, the guides and the routines " +
	"beside them are not."

// batchArgs is what the batch tool takes.
type batchArgs struct {
	// Commands are the batch members, in the order they run.
	Commands []batchCommandArgs `json:"commands"`
	// TimeoutMS is the budget for the whole batch, not per command.
	TimeoutMS *int `json:"timeout_ms,omitempty"`
}

// batchCommandArgs is one member of a batch.
//
// The command name is the wire name, and the member's params are that
// command's own params as the wire spells them — the tool cannot translate
// them, because every command has a different set.
type batchCommandArgs struct {
	Command string         `json:"command"`
	TabID   int            `json:"tab_id,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
}

// batchTabCommands are the batchable wire commands that act on a tab. tab:list
// takes none; tab:new and tab:close are forbidden in a batch and keep the
// extension's per-member forbidden_in_batch answer. A member without tab_id
// used to reach the extension with no tab to look up, where its origin
// resolved to null and it became an unapprovable origin_blocked.
var batchTabCommands = map[string]bool{
	"navigate":        true,
	"goBack":          true,
	"goForward":       true,
	"refresh":         true,
	"tab:switch":      true,
	"click":           true,
	"type":            true,
	"select":          true,
	"scroll":          true,
	"hover":           true,
	"gettext":         true,
	"gethtml":         true,
	"snapshot":        true,
	"screenshot":      true,
	"pageinfo":        true,
	"wait:element":    true,
	"wait:navigation": true,
}

// executeBatch runs a batch and renders it the way an agent reads it.
//
// It does not go through dispatch(), because dispatch() assumes one command
// with one tab: the site note it appends is the card for the tab the
// command landed on, and in a batch that tab is the one the last member
// ended on.
func (s *MCPServer) executeBatch(ctx context.Context, req *mcp.CallToolRequest, args batchArgs) (*mcp.CallToolResult, any, error) {
	if len(args.Commands) == 0 {
		return toolError("batch", "batch needs at least one command"), nil, nil
	}

	commands := make([]core.BatchCommand, 0, len(args.Commands))
	for index, cmd := range args.Commands {
		// TabID is omitempty on the wire, so a zero id reaches the extension
		// exactly like an absent one; refuse both here rather than let the
		// member become an origin_blocked with no approval path.
		if batchTabCommands[cmd.Command] && cmd.TabID == 0 {
			return toolError("batch", fmt.Sprintf(
				"batch member %d (%s) is missing tab_id — every command that acts on a tab must include the tab_id it runs on",
				index+1, cmd.Command)), nil, nil
		}
		var params json.RawMessage
		if len(cmd.Params) > 0 {
			encoded, err := json.Marshal(cmd.Params)
			if err != nil {
				return toolError("batch", fmt.Sprintf("encode params for %s: %v", cmd.Command, err)), nil, nil
			}
			params = encoded
		}
		commands = append(commands, core.BatchCommand{
			Command: cmd.Command,
			TabID:   cmd.TabID,
			Params:  params,
		})
	}

	// The budget is the caller's timeout_ms, or 30s when the caller did not
	// state one. It is deliberately not the session default: that is 10s,
	// which is shorter than a page load, so a batch that opens a page
	// would be cut off before the page opened.
	budget := core.DefaultBatchBudgetMs
	if args.TimeoutMS != nil {
		budget = core.ClampBatchBudget(*args.TimeoutMS)
	}

	browserID, failure := s.resolveTargetBrowser(sessionID(req))
	if failure != "" {
		return toolError("batch", failure), nil, nil
	}

	spec := commandSpec{
		name:   core.BatchCommandName,
		tabID:  0,
		params: core.BatchParams{BudgetMs: budget, Commands: commands},
		// The transport deadline is the budget plus the slack, so the
		// batch's own give-up lands before the router's backstop does.
		budget: time.Duration(budget) * time.Millisecond,
	}
	result, err := s.sendCommand(ctx, browserID, spec, transportTimeout(s, spec, args.TimeoutMS))
	if err != nil {
		return toolError("batch", err.Error()), nil, nil
	}
	result = withRecoveryHint(result)
	if result.Status != "ok" {
		return toolError("batch", commandErrorMessage(result, "batch failed")), nil, nil
	}

	var data core.BatchResponseData
	if len(result.Data) > 0 {
		if err := json.Unmarshal(result.Data, &data); err != nil {
			return toolError("batch", fmt.Sprintf("decode batch result: %v", err)), nil, nil
		}
	}

	return toolText(appendLearning(core.FormatBatchResults(data), result)), nil, nil
}

// batchCleanupArgs is what batch_cleanup takes.
//
// With neither field set it only lists. With BatchID it removes that one
// batch. With All it removes every one of them. The two are exclusive, and
// asking for both is a mistake rather than a request for something bigger.
type batchCleanupArgs struct {
	BatchID string `json:"batch_id,omitempty"`
	All     bool   `json:"all,omitempty"`
}

// batchCleanupResult is what batch_cleanup answers with.
//
// An object, always — the same shape memory_list uses, and for the same
// reason: a caller that has to parse the answer should not have to parse
// prose with a JSON array glued to it.
type batchCleanupResult struct {
	// Batches is what is on disk after the call. It is empty when there
	// is nothing there, which is not the same as there being nothing to
	// report.
	Batches []core.BatchFile `json:"batches"`
	// DeletedFiles and FreedBytes say what this call removed.
	DeletedFiles int   `json:"deletedFiles"`
	FreedBytes   int64 `json:"freedBytes"`
}

// executeBatchCleanup lists or deletes the batch result files.
//
// It is a daemon-local tool: it touches the data directory and nothing
// else, and it never reaches the browser.
func (s *MCPServer) executeBatchCleanup(_ context.Context, _ *mcp.CallToolRequest, args batchCleanupArgs) (*mcp.CallToolResult, any, error) {
	if args.BatchID != "" && args.All {
		return toolError("batch_cleanup", "give either a batch_id or all=true, not both"), nil, nil
	}

	deleted := 0
	var freed int64
	switch {
	case args.All:
		var err error
		deleted, freed, err = core.RemoveAllBatchFiles(s.dataDir)
		if err != nil {
			return toolError("batch_cleanup", err.Error()), nil, nil
		}
	case args.BatchID != "":
		var err error
		deleted, freed, err = core.RemoveBatchFiles(s.dataDir, args.BatchID)
		if err != nil {
			return toolError("batch_cleanup", err.Error()), nil, nil
		}
	}

	batches, err := core.ListBatchFiles(s.dataDir)
	if err != nil {
		return toolError("batch_cleanup", err.Error()), nil, nil
	}
	if batches == nil {
		batches = []core.BatchFile{}
	}
	out, err := json.MarshalIndent(batchCleanupResult{
		Batches:      batches,
		DeletedFiles: deleted,
		FreedBytes:   freed,
	}, "", "  ")
	if err != nil {
		return toolError("batch_cleanup", err.Error()), nil, nil
	}
	return toolText(string(out)), nil, nil
}
