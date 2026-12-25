// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"browser-bridge/internal/core"
)

const purposeGuidance = "Generic purpose for a new strategy (1-64 letters, digits, spaces and ordinary punctuation; no page text, names, accounts, URLs or IDs)"

func onlineMemoryCommands(g *globals) []*cobra.Command {
	var purpose string
	feedback := &cobra.Command{Use: "feedback <operation-id> <success|invalid|not_applicable|unknown>", Short: "Report the outcome of a recent read", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		return dispatch(cmd, g, "memory:feedback", map[string]any{"operationId": args[0], "outcome": args[1], "purpose": purpose})
	}}
	feedback.Flags().StringVar(&purpose, "purpose", "", purposeGuidance)
	// The pull through the running service, which is the only half that
	// can mint a recall id (ADR-0064): a recall id is a lease in the
	// daemon's own process and this process is not it.
	//
	// The key is the same one memory_show takes — the host and the url
	// the agent observed — and not a tab: a strategy is scoped to a Page
	// View, not to a browser handle. The url is optional; without it
	// every strategy for the host comes back, labelled as matched to no
	// page.
	search := &cobra.Command{
		Use:   "search <host> [url] [query]",
		Short: "Pull the host's learned read strategies through the running service",
		Long: "Pull the read strategies the control plane has learned for one host, through\n" +
			"the running service.\n\n" +
			"Unlike `bridge memory show`, which reads the store in this process, this\n" +
			"command goes through the daemon and can therefore hand back a recall id — the\n" +
			"lease that executes a strategy on the page it was learned from.\n\n" +
			"The url is the one you observed, and it narrows the pull to the page view you\n" +
			"are on. Without it every strategy for the host is returned, labelled as matched\n" +
			"to no page. The conditions each strategy lists are UNVERIFIED.",
		Args: cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]any{"host": args[0]}
			if len(args) > 1 {
				// The url and the query are both optional, and one
				// argument can be either. A url is recognisable — it
				// has a scheme — and a query is not (ADR-0064).
				if looksLikeURL(args[1]) {
					params["url"] = args[1]
					if len(args) > 2 {
						params["query"] = args[2]
					}
				} else {
					// The second argument is the query, so a third one
					// has nowhere to go. Dropping it silently would
					// search for something the caller did not ask
					// for and say nothing about it.
					if len(args) > 2 {
						return fail(cmd, g, "invalid_arguments",
							"a query takes one argument: bridge memory search <host> [url] [query]")
					}
					params["query"] = args[1]
				}
			}
			return dispatch(cmd, g, "memory:search", params)
		},
	}
	return []*cobra.Command{feedback, search}
}

// Keep existing data keys in place. Regular reads already return JSON objects.
func withLearning(data json.RawMessage, info *core.LearningInfo) json.RawMessage {
	if info == nil {
		return data
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return data
	}
	meta, _ := json.Marshal(info)
	var extra map[string]json.RawMessage
	_ = json.Unmarshal(meta, &extra)
	for k, v := range extra {
		fields[k] = v
	}
	raw, _ := json.Marshal(fields)
	return raw
}
func eligibilityNote(eligibility string) string {
	switch eligibility {
	case core.EligibilityCandidate:
		return " — can save as a new strategy with memory feedback"
	case core.EligibilityRecallOnly:
		return " — report outcome for this recall; cannot create a new candidate"
	case core.EligibilityNone:
		return " — cannot create a new candidate from this read"
	default:
		return ""
	}
}

// showLearning prints the learning plumbing of one result.
//
// The memory pointer is NOT printed here. The router already attaches it to a
// landing, and printing it here as well would say the same thing twice on
// every landing — once naming the MCP tool and once naming the CLI command
// (ADR-0064's "one fixed shape"). The pointer is printed once, by
// printMemoryPointer, in the CLI's own words; in --json mode it rides in the
// structured learning block instead, with its pull command rewritten for the
// CLI (see withLearning).
func showLearning(cmd *cobra.Command, info *core.LearningInfo) {
	if info == nil {
		return
	}
	w := cmd.OutOrStdout()
	if info.OperationID != "" {
		fmt.Fprintln(w, "operationId:", info.OperationID)
	}
	if info.Eligibility != "" {
		fmt.Fprintf(w, "learningEligibility: %s (%s)%s\n", info.Eligibility, info.Reason, eligibilityNote(info.Eligibility))
	}
	if info.Opportunity != "" {
		fmt.Fprintln(w, "learningOpportunity:", info.Opportunity)
	}
}
