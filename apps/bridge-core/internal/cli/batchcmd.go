// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

import (
	"encoding/json"
	"fmt"
	"time"

	"browser-bridge/internal/core"

	"github.com/spf13/cobra"
)

// The batch commands.
//
// `bridge batch` runs several commands in one round trip. `bridge batches`
// manages the result files a batch leaves behind when a result was too large
// to return.
//
// The two have different names on purpose: one is a verb and the other a
// noun group, which is the shape the CLI already uses for `bridge memory
// list|show|rm`.

// defaultBatchBudgetMs is the budget a batch gets when --timeout was not
// given.
//
// The global default is 10 seconds, which is shorter than a page load, so a
// batch that opens a page would be cut off before the page opened.
const defaultBatchBudgetMs = 30000

// newBatchCommand is `bridge batch <commands-json>`.
//
// The argument is a JSON array of commands, each spelled the way the wire
// spells it:
//
//	bridge --browser b-6e3ea4a5 batch '[
//	  {"command":"navigate","tabId":123,"params":{"url":"https://a.com"}},
//	  {"command":"snapshot","tabId":123,"params":{"filter":"interactive"}}]'
//
// JSON is the only shape that can carry a different parameter set per
// command; a flag per command would be twenty flags.
func newBatchCommand(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "batch <commands-json>",
		Short: "Run several browser commands in one round trip",
		Long: "Run several browser commands in one round trip.\n\n" +
			"The argument is a JSON array of commands, each spelled the way the wire spells it: " +
			"{\"command\": \"...\", \"tabId\": 123, \"params\": {...}}. The commands run in order " +
			"under one budget and come back as one result per command.\n\n" +
			"The budget is 30 seconds unless --timeout says otherwise, and it covers the whole " +
			"batch rather than each command. At most 20 commands fit in one batch, and tab:new, " +
			"tab:close and a nested batch are not allowed inside one.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var commands []core.BatchCommand
			if err := json.Unmarshal([]byte(args[0]), &commands); err != nil {
				return fail(cmd, g, "invalid_batch", fmt.Sprintf("decode batch commands: %v", err))
			}
			if len(commands) == 0 {
				return fail(cmd, g, "invalid_batch", "batch needs at least one command")
			}

			budget := defaultBatchBudgetMs
			if cmd.Flags().Changed("timeout") {
				budget = core.ClampBatchBudget(g.timeout)
			}
			params := map[string]any{
				"budgetMs": budget,
				"commands": commands,
			}

			// The transport deadline has to outlast the batch's own budget,
			// or the caller gives up while the batch is still finishing its
			// last command. The slack is the same one the control plane
			// gives the in-page waits: the batch reports its own timeout
			// first, and the caller's give-up is the backstop behind it.
			saved := g.timeout
			g.timeout = budget + int(core.InPageTimeoutSlack.Milliseconds())
			defer func() { g.timeout = saved }()

			data, err := sendCommand(cmd.Context(), g, core.BatchCommandName, params)
			if err != nil {
				return fail(cmd, g, "command_failed", err.Error())
			}
			if g.json {
				return printData(cmd, g, data)
			}
			var result core.BatchResponseData
			if err := json.Unmarshal(data, &result); err != nil {
				return fail(cmd, g, "command_failed", fmt.Sprintf("decode batch result: %v", err))
			}
			fmt.Fprintln(cmd.OutOrStdout(), core.FormatBatchResults(result))
			// A batch can land, and the control plane attaches the memory
			// pointer to the answer it finishes (ADR-0064). The batch has no
			// pointer of its own to compute — it is not a landing command —
			// so it prints the one it was given.
			printAttachedPointer(cmd, g)
			return nil
		},
	}
	return cmd
}

// newBatchesCommand is `bridge batches`, the noun group for the batch
// result files.
//
// They are not removed automatically: a result that was too large to return
// is written to a file and stays there until somebody asks for it to go.
func newBatchesCommand(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "batches",
		Short: "List or delete the batch result files on disk",
		Long: "List or delete the batch result files on disk.\n\n" +
			"A batch whose result was too large to return is written to a file under the data " +
			"directory, and those files are not removed automatically. They stay until they are " +
			"asked for.",
	}
	cmd.AddCommand(newBatchesListCommand(g))
	cmd.AddCommand(newBatchesRemoveCommand(g))
	return cmd
}

// newBatchesListCommand is `bridge batches ls`.
func newBatchesListCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List the batch result files on disk",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			env, err := EnvFromOSEnv()
			if err != nil {
				return err
			}
			batches, err := core.ListBatchFiles(env.DataDir())
			if err != nil {
				return fail(cmd, g, "batch_cleanup_failed", err.Error())
			}
			if g.json {
				return printJSONRows(cmd, g, batches)
			}
			if len(batches) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No batch result files yet.")
				return nil
			}
			for _, batch := range batches {
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%d files\t%d bytes\t%s\n",
					batch.ID, batch.Files, batch.Bytes,
					time.UnixMilli(batch.ModifiedAtMs).Format(time.RFC3339))
			}
			return nil
		},
	}
}

// newBatchesRemoveCommand is `bridge batches rm`.
func newBatchesRemoveCommand(g *globals) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "rm <batch-id>",
		Short: "Delete the batch result files of one batch, or of all of them",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !all && len(args) == 0 {
				return fail(cmd, g, "invalid_arguments",
					"give a batch id, or --all to delete every batch result file")
			}
			if all && len(args) > 0 {
				return fail(cmd, g, "invalid_arguments", "give either a batch id or --all, not both")
			}
			env, err := EnvFromOSEnv()
			if err != nil {
				return err
			}
			var files int
			var bytes int64
			if all {
				files, bytes, err = core.RemoveAllBatchFiles(env.DataDir())
			} else {
				files, bytes, err = core.RemoveBatchFiles(env.DataDir(), args[0])
			}
			if err != nil {
				return fail(cmd, g, "batch_cleanup_failed", err.Error())
			}
			if g.json {
				return printJSONRows(cmd, g, map[string]any{
					"deletedFiles": files,
					"freedBytes":   bytes,
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed %d files (%d bytes).\n", files, bytes)
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Delete every batch result file")
	return cmd
}
