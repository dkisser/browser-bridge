// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"browser-bridge/internal/core"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type feedbackArgs struct {
	OperationID string `json:"operation_id"`
	Outcome     string `json:"outcome"`
	Purpose     string `json:"purpose,omitempty"`
}
type searchArgs struct {
	Host  string `json:"host"`
	Query string `json:"query,omitempty"`
	TabID int    `json:"tab_id,omitempty"`
}

func (s *MCPServer) executeFeedback(ctx context.Context, req *mcp.CallToolRequest, a feedbackArgs) (*mcp.CallToolResult, any, error) {
	return s.onlineMemory(ctx, req, "memory_feedback", commandSpec{name: "memory:feedback", params: map[string]any{"operationId": a.OperationID, "outcome": a.Outcome, "purpose": a.Purpose}})
}
func (s *MCPServer) executeSearch(ctx context.Context, req *mcp.CallToolRequest, a searchArgs) (*mcp.CallToolResult, any, error) {
	return s.onlineMemory(ctx, req, "memory_search", commandSpec{name: "memory:search", tabID: a.TabID, params: map[string]any{"host": a.Host, "query": a.Query}})
}
func (s *MCPServer) onlineMemory(ctx context.Context, req *mcp.CallToolRequest, name string, spec commandSpec) (*mcp.CallToolResult, any, error) {
	result, fail := s.dispatch(ctx, req, name, spec, nil, "memory request failed")
	if fail != nil {
		return fail, nil, nil
	}
	if name == "memory_search" {
		var info core.LearningInfo
		if json.Unmarshal(result.Data, &info) == nil && len(info.Recommendations) > 0 {
			return toolText(learningText(&info)), nil, nil
		}
	}
	return toolText(string(result.Data)), nil, nil
}
func eligibilityHint(eligibility string) string {
	switch eligibility {
	case core.EligibilityCandidate:
		return ` — can create a candidate with memory_feedback(operation_id, outcome="success", purpose="...")`
	case core.EligibilityRecallOnly:
		return " — report this recall's outcome with memory_feedback; cannot create a new candidate"
	case core.EligibilityNone:
		return " — cannot create a new candidate from this read"
	default:
		return ""
	}
}

func learningText(info *core.LearningInfo) string {
	if info == nil {
		return ""
	}
	var b strings.Builder
	if info.OperationID != "" {
		fmt.Fprintf(&b, "operation_id: %s\n", info.OperationID)
	}
	if info.Eligibility != "" {
		fmt.Fprintf(&b, "learning_eligibility: %s (%s)%s\n", info.Eligibility, info.Reason, eligibilityHint(info.Eligibility))
	}
	if info.Opportunity != "" {
		fmt.Fprintf(&b, "%s Use memory_feedback if useful.\n", info.Opportunity)
	}
	for _, tip := range info.Recommendations {
		fmt.Fprintf(&b, "[%s] %s (%s)", tip.Status, tip.Purpose, tip.Selector)
		if tip.ID != "" {
			name := map[string]string{"snapshot": "snapshot", "gettext": "get_text", "gethtml": "get_html"}[tip.Command]
			fmt.Fprintf(&b, " %s recall_id=%s", name, tip.ID)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func readParams(args selectorTabArgs) any {
	if args.RecallID == "" {
		return selectorTabParams{DOMGuard: args.guard(), Selector: args.Selector, TabID: args.TabID}
	}
	return struct {
		core.DOMGuard
		Recall   string `json:"recallId"`
		Selector string `json:"selector,omitempty"`
	}{args.guard(), args.RecallID, args.Selector}
}
