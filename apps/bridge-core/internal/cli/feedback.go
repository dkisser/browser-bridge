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
	search := &cobra.Command{Use: "search <host> [query]", Short: "Search site knowledge online. Specify --tab after observing it to get recall IDs.", Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
		params := map[string]any{"host": args[0]}
		if len(args) > 1 {
			params["query"] = args[1]
		}
		return dispatch(cmd, g, "memory:search", params)
	}}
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
	for _, r := range info.Recommendations {
		fmt.Fprintf(w, "[%s] %s (%s)", r.Status, r.Purpose, r.Selector)
		if r.ID != "" {
			fmt.Fprintf(w, "  %s --recall-id %s", r.Command, r.ID)
		}
		fmt.Fprintln(w)
	}
}
