// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"browser-bridge/internal/core"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxReadResultChars is MAX_READ_RESULT_CHARS in packages/shared/src/constants.ts.
//
// It is core's constant because the batch renderer measures the same limit
// against the same thing, and two copies of the number would be two chances
// for the two surfaces to disagree about what fits in a response.
const maxReadResultChars = core.MaxReadResultChars

// selectorMatchedButEmptyMessage is selectorMatchedButEmptyMessage in
// packages/shared/src/messages.ts.
func selectorMatchedButEmptyMessage(selector string) string {
	return fmt.Sprintf("The element matched by \"%s\" has no text content — it is "+
		"empty, hidden, or not yet rendered. If you expected list or feed "+
		"items here, the page may virtualize its list; a full-page snapshot "+
		"shows what is actually in the DOM right now.", selector)
}

// defaultMaxCharsForFilter is defaultMaxCharsForFilter in
// packages/shared/src/snapshot.ts (8000 interactive, 3000 full).
func defaultMaxCharsForFilter(filter string) int {
	if filter == "full" {
		return 3000
	}
	return 8000
}

// jsTrimSpace mirrors String.prototype.trim (WhiteSpace ∪ LineTerminator):
// like strings.TrimSpace plus U+FEFF, minus U+0085.
func jsTrimSpace(s string) string {
	return strings.Trim(s, "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}

// executePageinfo is executePageinfo in src/mcp/tools/pageinfo.ts.
func (s *MCPServer) executePageinfo(ctx context.Context, req *mcp.CallToolRequest, args tabIDTimeoutArgs) (*mcp.CallToolResult, any, error) {
	result, fail := s.dispatch(ctx, req, "pageinfo", commandSpec{
		name:   "pageinfo",
		tabID:  args.TabID,
		params: tabParams{TabID: args.TabID},
	}, args.TimeoutMS, "pageinfo failed")
	if fail != nil {
		return fail, nil, nil
	}
	text, err := core.IndentJSON(result.Data, "{}")
	if err != nil {
		return toolError("pageinfo", fmt.Sprintf("pageinfo failed: %v", err)), nil, nil
	}
	return toolText(text), nil, nil
}

// executePolicyStatus reports one origin's Read grant, Write grant and the
// current Permission mode (ADR-0074). The extension is the only holder of
// policy state, so this asks it and renders its answer verbatim — including
// an explicit "none" for an origin with no grant. No local fallback: an
// unreachable or failing extension is an error, never a guessed answer.
func (s *MCPServer) executePolicyStatus(ctx context.Context, req *mcp.CallToolRequest, args policyStatusArgs) (*mcp.CallToolResult, any, error) {
	result, fail := s.dispatch(ctx, req, "policy_status", commandSpec{
		name:   "policy:status",
		params: policyStatusParams{Origin: args.Origin},
	}, args.TimeoutMS, "policy:status failed")
	if fail != nil {
		return fail, nil, nil
	}
	text, err := core.IndentJSON(result.Data, "{}")
	if err != nil {
		return toolError("policy_status", fmt.Sprintf("policy:status failed: %v", err)), nil, nil
	}
	return toolText(text), nil, nil
}

// executeTabList is executeTabList in src/mcp/tools/tab-list.ts.
func (s *MCPServer) executeTabList(ctx context.Context, req *mcp.CallToolRequest, args timeoutOnlyArgs) (*mcp.CallToolResult, any, error) {
	result, fail := s.dispatch(ctx, req, "tab_list", commandSpec{
		name:   "tab:list",
		params: blankParams{},
	}, args.TimeoutMS, "tab:list failed")
	if fail != nil {
		return fail, nil, nil
	}
	text, err := core.IndentJSON(result.Data, "[]")
	if err != nil {
		return toolError("tab_list", fmt.Sprintf("tab:list failed: %v", err)), nil, nil
	}
	return toolText(text), nil, nil
}

// executeGettext is executeGettext in src/mcp/tools/get-text.ts.
func (s *MCPServer) executeGettext(ctx context.Context, req *mcp.CallToolRequest, args selectorTabArgs) (*mcp.CallToolResult, any, error) {
	if args.Selector == "" && args.RecallID == "" {
		return toolError("read", "provide selector or recall_id"), nil, nil
	}
	result, fail := s.dispatch(ctx, req, "get_text", commandSpec{
		name:   "gettext",
		tabID:  args.TabID,
		params: readParams(args),
	}, args.TimeoutMS, "gettext failed")
	if fail != nil {
		return fail, nil, nil
	}
	var data gettextResult
	// `data.text ?? ''`: a missing or null field reads as empty.
	_ = json.Unmarshal(result.Data, &data)
	text := ""
	if data.Text != nil {
		text = *data.Text
	}
	if jsTrimSpace(text) == "" {
		return toolText(appendLearning(selectorMatchedButEmptyMessage(args.Selector), result)), nil, nil
	}
	if n := core.UTF16Length(text); n > maxReadResultChars {
		return toolError("get_text", appendLearning(fmt.Sprintf("get_text matched %d chars — almost certainly "+
			"whole-page text (nav, ads, sidebars included), not the "+
			"content you want. Take a snapshot to find the content "+
			"container, then narrow with a selector.", n), result)), nil, nil
	}
	return toolText(appendLearning(text, result)), nil, nil
}

// executeGethtml is executeGethtml in src/mcp/tools/get-html.ts. Where the TS
// crashes on a missing data field, a missing html reads as "" here.
func (s *MCPServer) executeGethtml(ctx context.Context, req *mcp.CallToolRequest, args selectorTabArgs) (*mcp.CallToolResult, any, error) {
	if args.Selector == "" && args.RecallID == "" {
		return toolError("read", "provide selector or recall_id"), nil, nil
	}
	result, fail := s.dispatch(ctx, req, "get_html", commandSpec{
		name:   "gethtml",
		tabID:  args.TabID,
		params: readParams(args),
	}, args.TimeoutMS, "gethtml failed")
	if fail != nil {
		return fail, nil, nil
	}
	var data gethtmlResult
	_ = json.Unmarshal(result.Data, &data)
	if n := core.UTF16Length(data.HTML); n > maxReadResultChars {
		return toolError("get_html", appendLearning(fmt.Sprintf("get_html matched %d chars — almost certainly "+
			"whole-page chrome (nav, ads, sidebars), not the content you "+
			"want. Take a snapshot to find the content container, then "+
			"narrow with a selector.", n), result)), nil, nil
	}
	return toolText(appendLearning(data.HTML, result)), nil, nil
}

type snapshotArgs struct {
	RecallID string `json:"recall_id,omitempty"`
	DOMArgs
	Selector  *string `json:"selector,omitempty"`
	Filter    *string `json:"filter,omitempty"`
	MaxChars  *int    `json:"max_chars,omitempty"`
	TabID     int     `json:"tab_id"`
	TimeoutMS *int    `json:"timeout_ms,omitempty"`
}

// executeSnapshot is executeSnapshot in src/mcp/tools/snapshot.ts.
func (s *MCPServer) executeSnapshot(ctx context.Context, req *mcp.CallToolRequest, args snapshotArgs) (*mcp.CallToolResult, any, error) {
	filter := "interactive"
	if args.Filter != nil {
		filter = *args.Filter
	}
	maxChars := defaultMaxCharsForFilter(filter)
	if args.MaxChars != nil {
		maxChars = *args.MaxChars
	}
	var params any = snapshotParams{DOMGuard: args.guard(), Selector: args.Selector, Filter: filter, MaxChars: maxChars, TabID: args.TabID}
	if args.RecallID != "" {
		if args.Selector != nil || args.Filter != nil || args.Expected != nil {
			return toolError("snapshot", "cannot override recalled target"), nil, nil
		}
		recall := map[string]any{"recallId": args.RecallID, "documentId": args.DocumentID}
		if args.MaxChars != nil {
			recall["max_chars"] = *args.MaxChars
		}
		params = recall
	}
	result, fail := s.dispatch(ctx, req, "snapshot", commandSpec{name: "snapshot", tabID: args.TabID, params: params}, args.TimeoutMS, "snapshot failed")
	if fail != nil {
		return fail, nil, nil
	}
	var data snapshotResult
	_ = json.Unmarshal(result.Data, &data)
	truncated := ""
	if data.Truncated {
		truncated = " | truncated"
	}
	stats := fmt.Sprintf("[%d/%d nodes | tier=%d%s]", data.NodesEmitted, data.NodesTotal, data.Tier, truncated)
	// A snapshot returns observation and nothing else (ADR-0064): the
	// tree, the refs and the document id. Nothing about the site is attached
	// to it, because a stored claim about a site is not an observation of the
	// page and an agent reading both would not be able to tell them apart.
	if data.DocumentID != "" {
		data.Snapshot = "document_id: " + data.DocumentID + "\n" + data.Snapshot
	}
	return toolText(appendLearning(data.Snapshot+"\n\n"+stats, result)), nil, nil
}

type screenshotArgs struct {
	TabID     int  `json:"tab_id"`
	TimeoutMS *int `json:"timeout_ms,omitempty"`
}

// dataURLPrefix captures the MIME subtype from the data URL head in
// executeScreenshot (src/mcp/tools/screenshot.ts). The TS regex strips the
// prefix; we capture group 1 to set ImageContent.MIMEType correctly — the
// underlying bytes can be JPEG / WebP / PNG and reporting "image/png" for
// any of them breaks downstream clients that validate the MIME or save the
// bytes under the declared extension.
var dataURLPrefix = regexp.MustCompile(`^data:image/([a-zA-Z]+);base64,`)

// defaultScreenshotMIMEType is the fallback when the extension returns a
// data URL with an unrecognised subtype. PNG is the most common format the
// extension captures; if the head is missing entirely the bytes are
// rejected upstream with "Screenshot failed: browser returned no image
// data".
const defaultScreenshotMIMEType = "image/png"

// executeScreenshot is executeScreenshot in src/mcp/tools/screenshot.ts,
// returning MCP image content. The TS passes the base64 payload through
// verbatim; the go-sdk's ImageContent carries decoded bytes, so the payload
// is decoded and re-encoded (canonically) on the way out.
func (s *MCPServer) executeScreenshot(ctx context.Context, req *mcp.CallToolRequest, args screenshotArgs) (*mcp.CallToolResult, any, error) {
	result, fail := s.dispatch(ctx, req, "screenshot", commandSpec{
		name:   "screenshot",
		tabID:  args.TabID,
		params: screenshotParams{TabID: args.TabID},
	}, args.TimeoutMS, "Screenshot failed")
	if fail != nil {
		return fail, nil, nil
	}
	var data screenshotResult
	_ = json.Unmarshal(result.Data, &data)
	match := dataURLPrefix.FindStringSubmatch(data.DataURL)
	if match == nil {
		return toolError("screenshot", "Screenshot failed: browser returned no image data"), nil, nil
	}
	mimeType := "image/" + strings.ToLower(match[1])
	if mimeType == "" || mimeType == "image/" {
		mimeType = defaultScreenshotMIMEType
	}
	encoded := strings.TrimPrefix(data.DataURL, match[0])
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return toolError("screenshot", fmt.Sprintf("Screenshot failed: invalid base64 image data: %v", err)), nil, nil
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.ImageContent{Data: raw, MIMEType: mimeType}},
	}, nil, nil
}
