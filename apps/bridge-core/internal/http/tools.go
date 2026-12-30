// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"browser-bridge/internal/core"
)

// Description fragments from src/mcp/tool-descriptions.ts.
const (
	tabIDGuidance    = "Requires a valid tab_id — call tab_list first to discover open tabs."
	selectorGuidance = `The selector must exist on the page — if you have not seen the DOM yet, ` +
		`call snapshot first and use a rendered selector or its @eN ref. A ` +
		`semantic guess like "article" only matches real <article> tags.`
)

// toolText is the FastMCP shape for a tool returning a plain string:
// one text content part, no error flag.
func toolText(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

// toolError maps a thrown Error to the wire shape FastMCP produces for
// non-UserError failures: text content prefixed with "Tool '<name>'
// execution failed: " and isError set.
func toolError(name, message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("Tool '%s' execution failed: %s", name, message)}},
		IsError: true,
	}
}

// sessionID mirrors the `sessionId ?? 'anonymous'` fallback in every TS
// tool registration.
func sessionID(req *mcp.CallToolRequest) string {
	if session := req.GetSession(); session != nil {
		if id := session.ID(); id != "" {
			return id
		}
	}
	return "anonymous"
}

// commandTimeout applies `args.timeout_ms ?? session.defaultTimeoutMs` from
// the TS tools (the session default is server-wide here).
func (s *MCPServer) commandTimeout(timeoutMS *int) time.Duration {
	if timeoutMS != nil {
		return time.Duration(*timeoutMS) * time.Millisecond
	}
	return s.defaultTimeout
}

// dispatch is the shared head of every command tool: resolve the target
// browser (honoring set_browser), send the command, apply recovery hints,
// and map failures to the FastMCP tool-error shape. On success it returns
// the response payload and a nil result.
func (s *MCPServer) dispatch(ctx context.Context, req *mcp.CallToolRequest, toolName string, spec commandSpec, timeoutMS *int, errFallback string) (core.ResponsePayload, *mcp.CallToolResult) {
	browserID, failure := s.resolveTargetBrowser(sessionID(req))
	if failure != "" {
		return core.ResponsePayload{}, toolError(toolName, failure)
	}
	result, err := s.sendCommand(ctx, browserID, spec, transportTimeout(s, spec, timeoutMS))
	if err != nil {
		return core.ResponsePayload{}, toolError(toolName, err.Error())
	}
	result = withRecoveryHint(result)
	if result.Status != "ok" {
		// A failed call still got recorded by the router; there is no card to
		// add to an error, and ADR-0003's recovery text already says what to do.
		fail := toolError(toolName, appendLearning(commandErrorMessage(result, errFallback), result))
		if result.Memory != nil {
			fail.StructuredContent = map[string]any{
				"status":  "error",
				"error":   result.Error,
				"message": result.Message,
				"reason":  result.Memory.Reason,
				"hint":    result.Memory.Hint,
			}
		}
		return core.ResponsePayload{}, fail
	}
	return result, nil
}

// appendLearning puts the learning plumbing and the landing's memory pointer
// after a tool's own output.
//
// What it adds is never a claim about the site: an operation id and whether
// the read could be remembered, or — on a landing — the pointer saying this
// host has learned read strategies and here is how to pull them (ADR-0064).
// The knowledge itself is never pushed.
func appendLearning(text string, result core.ResponsePayload) string {
	note := learningText(result.Learning)
	if note == "" {
		return text
	}
	if text == "" {
		return note
	}
	return text + "\n\n" + note
}

// runMessageTool is the shared shape of tools whose success output is
// `result.message ?? fallback`. transform, when non-nil, rewrites the
// acknowledgement before the learning note is appended.
func (s *MCPServer) runMessageTool(ctx context.Context, req *mcp.CallToolRequest, toolName string, spec commandSpec, timeoutMS *int, errFallback, okFallback string, transform func(string, json.RawMessage) string) (*mcp.CallToolResult, any, error) {
	result, fail := s.dispatch(ctx, req, toolName, spec, timeoutMS, errFallback)
	if fail != nil {
		return fail, nil, nil
	}
	text := okFallback
	if result.Message != "" {
		text = result.Message
	}
	if transform != nil {
		text = transform(text, result.Data)
	}
	return toolText(appendLearning(text, result)), nil, nil
}

// channelSender is the core.TextSender half of the in-process
// sendCommand: it captures the single response envelope the router routes
// back for the command's id.
type channelSender struct {
	ch chan string
}

func (s channelSender) Send(text string) {
	// Exactly one response is routed per command id; the buffer absorbs it
	// even if the caller has already timed out.
	select {
	case s.ch <- text:
	default:
	}
}

// Tool annotations are advisory (ADR-0074): enforcement stays in the
// extension, so a host that ignores them changes nothing and a host that
// trusts them cannot grant anything the extension will not still gate. Only
// tools that never change what a tab holds declare readOnlyHint — navigate
// and tab_new change a page and stay unannotated. tab_close alone declares
// destructiveHint.
func readOnlyAnnotation() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true}
}

func destructiveAnnotation() *mcp.ToolAnnotations {
	destructive := true
	return &mcp.ToolAnnotations{DestructiveHint: &destructive}
}

// registerTools wires all tools in the same order as src/mcp/server.ts.
// (The go-sdk serves tools/list sorted by name; FastMCP served it in
// registration order. The MCP spec treats the list as a set.)
func (s *MCPServer) registerTools(mcpServer *mcp.Server) {
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "list_browsers",
		Description: "List all browsers connected to Browser Bridge. Call this first before any other tool; use set_browser when multiple browsers are online.",
		InputSchema: toolInputSchemas["list_browsers"],
		Annotations: readOnlyAnnotation(),
	}, s.executeListBrowsers)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "set_browser",
		Description: "Explicitly choose which connected browser to control for this MCP session. Requires a browserId obtained from list_browsers.",
		InputSchema: toolInputSchemas["set_browser"],
	}, s.executeSetBrowser)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "navigate",
		Description: "Navigate a specific tab of the selected browser to a URL. " + tabIDGuidance,
		InputSchema: toolInputSchemas["navigate"],
	}, s.executeNavigate)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "go_back",
		Description: "Go back one page in the browser history. " + tabIDGuidance,
		InputSchema: toolInputSchemas["go_back"],
	}, s.executeGoBack)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "go_forward",
		Description: "Go forward one page in the browser history. " + tabIDGuidance,
		InputSchema: toolInputSchemas["go_forward"],
	}, s.executeGoForward)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "refresh",
		Description: "Refresh the current page. " + tabIDGuidance,
		InputSchema: toolInputSchemas["refresh"],
	}, s.executeRefresh)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "tab_list",
		Description: "List all tabs in the selected browser. Each entry's inAgentGroup field marks membership in the 'browser-bridge' tab group.",
		InputSchema: toolInputSchemas["tab_list"],
		Annotations: readOnlyAnnotation(),
	}, s.executeTabList)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "tab_new",
		Description: "Open a new tab in the selected browser. Defaults to opening in the background (active=false). New tabs are automatically placed in the 'browser-bridge' tab group.",
		InputSchema: toolInputSchemas["tab_new"],
	}, s.executeTabNew)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "tab_close",
		Description: "Close a tab in the selected browser by tab ID. " + tabIDGuidance,
		InputSchema: toolInputSchemas["tab_close"],
		Annotations: destructiveAnnotation(),
	}, s.executeTabClose)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "tab_switch",
		Description: "Switch to a tab by its ID in the selected browser. " + tabIDGuidance,
		InputSchema: toolInputSchemas["tab_switch"],
	}, s.executeTabSwitch)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "click",
		Description: "Click an element in the selected browser by CSS selector. " + selectorGuidance + " " + tabIDGuidance,
		InputSchema: toolInputSchemas["click"],
	}, s.executeClick)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "type",
		Description: "Type text into an input element in the selected browser. " + selectorGuidance + " " + tabIDGuidance,
		InputSchema: toolInputSchemas["type"],
	}, s.executeType)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "select",
		Description: "Select an option from a dropdown in the selected browser by CSS selector. " + selectorGuidance + " " + tabIDGuidance,
		InputSchema: toolInputSchemas["select"],
	}, s.executeSelect)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "scroll",
		Description: "Scroll the page or an element in the selected browser. " + tabIDGuidance,
		InputSchema: toolInputSchemas["scroll"],
	}, s.executeScroll)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "hover",
		Description: "Hover over an element in the selected browser by CSS selector. " + selectorGuidance + " " + tabIDGuidance,
		InputSchema: toolInputSchemas["hover"],
	}, s.executeHover)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "get_text",
		Description: "Get the text content of an element by CSS selector. " + selectorGuidance + " " + tabIDGuidance,
		InputSchema: toolInputSchemas["get_text"],
		Annotations: readOnlyAnnotation(),
	}, s.executeGettext)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "get_html",
		Description: "Get the raw innerHTML of an element by CSS selector. Escape hatch for untouched markup — prefer the snapshot tool for reading and understanding page content. " + selectorGuidance + " " + tabIDGuidance,
		InputSchema: toolInputSchemas["get_html"],
		Annotations: readOnlyAnnotation(),
	}, s.executeGethtml)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name: "snapshot",
		Description: "Take a compact, budgeted snapshot of the page: interactive " +
			"elements (links, buttons, text boxes, checkboxes, combos) and " +
			"headings, with stable @eN refs you can pass to other tools as " +
			"selectors (e.g. \"@e12\"). Use this to see what you can ACT ON. " +
			"The default filter is interactive; pass filter=\"full\" for the " +
			"complete pseudo-tree including text runs, images and structural " +
			"containers. To READ page content (article body, email subjects, " +
			"feed items), use get_text instead — it returns plain text and is " +
			"the right tool for reading. When output is truncated, text runs " +
			"may be replaced by placeholders (full filter) or dropped " +
			"(interactive filter); narrow with selector or raise max_chars. " +
			"A snapshot returns what the page says and nothing else: no site " +
			"knowledge rides on it, and the learned read strategies for this " +
			"host are pulled with memory_show. " +
			tabIDGuidance,
		InputSchema: toolInputSchemas["snapshot"],
		Annotations: readOnlyAnnotation(),
	}, s.executeSnapshot)
	// Deliberately unannotated: ADR-0071 makes a screenshot select and
	// photograph the named tab, changing which tab the human is looking at —
	// a change, not a read-only observation. tab_switch is unannotated for
	// the same reason.
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "screenshot",
		Description: "Take a screenshot of the selected browser. For getting html or text content, use the get_html or get_text tools first. " + tabIDGuidance,
		InputSchema: toolInputSchemas["screenshot"],
	}, s.executeScreenshot)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "pageinfo",
		Description: "Get title, URL, and active status of a specific tab. " + tabIDGuidance,
		InputSchema: toolInputSchemas["pageinfo"],
		Annotations: readOnlyAnnotation(),
	}, s.executePageinfo)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name: "policy_status",
		Description: "Report one origin's Read grant and Write grant (none, session or always) and the current " +
			"Permission mode, so you can tell before sending a command whether it will be held. " +
			"Read-only: it changes no grant and no mode, works for any origin (approved or not), " +
			"and fails with an error rather than guessing when the extension cannot answer.",
		InputSchema: toolInputSchemas["policy_status"],
		Annotations: readOnlyAnnotation(),
	}, s.executePolicyStatus)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "wait_element",
		Description: "Wait for an element to appear in the selected browser by CSS selector. " + selectorGuidance + " " + tabIDGuidance,
		InputSchema: toolInputSchemas["wait_element"],
		Annotations: readOnlyAnnotation(),
	}, s.executeWaitElement)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "wait_navigation",
		Description: "Wait for navigation to complete in the selected browser. " + tabIDGuidance,
		InputSchema: toolInputSchemas["wait_navigation"],
		Annotations: readOnlyAnnotation(),
	}, s.executeWaitNavigation)
	// The memory tools read the store, not the browser: no tab_id, no
	// timeout_ms, and no dispatch (which would spend the landing's site card).
	// Their descriptions carry the discovery guidance ADR-0003 says belongs
	// here — these are the tools an agent has to remember to reach for, so the
	// moment to say when is the description.
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "memory_list",
		Description: "List every host Browser Bridge has learned read strategies for. Read-only, and it does not touch the browser. Call memory_show with a host from this list to pull the strategies.",
		InputSchema: toolInputSchemas["memory_list"],
		Annotations: readOnlyAnnotation(),
	}, s.executeMemoryList)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name: "memory_show",
		Description: "Pull the read strategies Browser Bridge has learned for one host. Pass the url you observed — " +
			"the url a snapshot reports — to get the strategies scoped to that page view, each with its " +
			"purpose, its status, the structural conditions it requires, the last time it was adopted and " +
			"the recall_id that executes it. Pass no url to get every strategy for the host, labelled as " +
			"matched to no page. " +
			"The conditions are UNVERIFIED: a pull reads the store and checks nothing against a page, so a " +
			"strategy is a hypothesis until it matches. Execute one by its recall_id — that is the only form " +
			"that carries the strategy's scope, and the extension rechecks host, path and landmarks before it " +
			"reads, refusing on a mismatch and never widening the read to the whole page. A stored structural " +
			"selector issued on its own is an ordinary read: scoped to that selector, never widened, but not " +
			"checked against the view the strategy was learned on. " +
			"Any human-written site guide for the host follows the strategies. " +
			"\"no strategies for <host>\" is a normal answer, not a failure — carry on without one. " +
			"Pass raw=true for the structured pull instead of the rendering. " +
			"Read-only: strategies are machine-owned and guides are written at a human's request, so neither " +
			"is editable from here.",
		InputSchema: toolInputSchemas["memory_show"],
		Annotations: readOnlyAnnotation(),
	}, s.executeMemoryShow)
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name: "memory_feedback",
		Description: "Report success, invalid, not_applicable or unknown for a recent operation_id. " +
			"Check learning_eligibility on the read result first: candidate means the read can be saved as a new strategy " +
			"with outcome=success and a generic purpose (1-64 letters including Chinese, digits, spaces and ordinary punctuation " +
			"such as . , ' ? — no page text, names, accounts, URLs, IDs or markup); recall_only means report the recalled strategy's outcome " +
			"(it cannot create a new candidate); none means the read cannot create a candidate. " +
			"On failure, read the structured error code (unknown_operation, read_not_learnable, purpose_required, invalid_purpose) " +
			"and follow its hint — a purpose error can be retried with the same operation_id.",
		InputSchema: toolInputSchemas["memory_feedback"],
	}, s.executeFeedback)
	mcp.AddTool(mcpServer, &mcp.Tool{Name: "memory_search", Description: "Search the read strategies learned for one host. Takes the same key as memory_show — the host and the url you observed — plus an optional query. Returns the matching strategies with their recall_ids.", InputSchema: toolInputSchemas["memory_search"], Annotations: readOnlyAnnotation()}, s.executeSearch)
	// The batch tool runs several commands in one round trip. It is the one
	// tool here that is about the shape of a task rather than about the
	// browser: it exists to cut the number of agent turns, and its
	// description says when to reach for it.
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "batch",
		Description: batchDescription,
		InputSchema: toolInputSchemas["batch"],
	}, s.executeBatch)
	// The cleanup tool is daemon-local, like the memory tools: it reads and
	// deletes files under the data directory, and it does not touch the
	// browser.
	mcp.AddTool(mcpServer, &mcp.Tool{
		Name:        "batch_cleanup",
		Description: batchCleanupDescription,
		InputSchema: toolInputSchemas["batch_cleanup"],
	}, s.executeBatchCleanup)
}

// --- Argument shapes (json tags match the zod property names) ---

type timeoutOnlyArgs struct {
	TimeoutMS *int `json:"timeout_ms,omitempty"`
}

type policyStatusArgs struct {
	Origin    string `json:"origin"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type setBrowserArgs struct {
	BrowserID string `json:"browserId"`
}

type tabIDTimeoutArgs struct {
	TabID     int  `json:"tab_id"`
	TimeoutMS *int `json:"timeout_ms,omitempty"`
}

type navigateArgs struct {
	URL       string `json:"url"`
	TabID     int    `json:"tab_id"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type tabNewArgs struct {
	URL       *string `json:"url,omitempty"`
	Active    *bool   `json:"active,omitempty"`
	TimeoutMS *int    `json:"timeout_ms,omitempty"`
}

// DOMArgs binds an MCP command to the document observed by its caller.
type DOMArgs struct {
	DocumentID *string           `json:"document_id,omitempty"`
	Expected   map[string]string `json:"expected,omitempty"`
}

func (a DOMArgs) guard() core.DOMGuard {
	return core.DOMGuard{DocumentID: a.DocumentID, Expected: a.Expected}
}

type selectorTabArgs struct {
	RecallID string `json:"recall_id,omitempty"`
	DOMArgs
	Selector  string `json:"selector"`
	TabID     int    `json:"tab_id"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type typeArgs struct {
	DOMArgs
	Selector  string `json:"selector"`
	Text      string `json:"text"`
	Submit    *bool  `json:"submit,omitempty"`
	TabID     int    `json:"tab_id"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type selectArgs struct {
	DOMArgs
	Selector  string `json:"selector"`
	Value     string `json:"value"`
	TabID     int    `json:"tab_id"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type scrollArgs struct {
	DOMArgs
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Selector  string `json:"selector"`
	TabID     int    `json:"tab_id"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

// --- Session tools ---

// executeListBrowsers is executeListBrowsers in src/mcp/tools/list-browsers.ts;
// fetchBrowserList's WS round-trip becomes an in-process registry read.
func (s *MCPServer) executeListBrowsers(_ context.Context, _ *mcp.CallToolRequest, _ timeoutOnlyArgs) (*mcp.CallToolResult, any, error) {
	browsers := s.registry.ListBrowsers()
	if len(browsers) == 0 {
		return toolText("No browsers connected."), nil, nil
	}
	return toolText(formatBrowserList(browsers)), nil, nil
}

// executeSetBrowser is executeSetBrowser in src/mcp/tools/set-browser.ts.
// Note the TS original does not validate that the browser exists; the error
// surfaces at the next command through resolveBrowser.
func (s *MCPServer) executeSetBrowser(_ context.Context, req *mcp.CallToolRequest, args setBrowserArgs) (*mcp.CallToolResult, any, error) {
	s.sessions.set(sessionID(req), args.BrowserID)
	return toolText(fmt.Sprintf("Browser set to \"%s\" for this session.", args.BrowserID)), nil, nil
}

// --- Navigation ---

func (s *MCPServer) executeNavigate(ctx context.Context, req *mcp.CallToolRequest, args navigateArgs) (*mcp.CallToolResult, any, error) {
	// The extension's own wait for the page to reach 'complete' gets the
	// caller's budget, and the transport gets the slack on top — the same
	// arrangement as the wait commands, so a stalled navigation reports
	// "Navigation timeout" from the extension rather than a bare control-plane
	// timeout on a command that is still running.
	budget := s.commandTimeout(args.TimeoutMS)
	return s.runMessageTool(ctx, req, "navigate", commandSpec{
		name:   "navigate",
		tabID:  args.TabID,
		params: navParams{URL: args.URL, TabID: args.TabID, Timeout: int(budget.Milliseconds())},
		// budget makes transportTimeout use budget+waitSlack, and
		// signals that params carries an in-page budget.
		budget: budget,
	}, args.TimeoutMS, "Navigation failed",
		fmt.Sprintf("Navigated to %s in tab %d", args.URL, args.TabID), nil)
}

// goBack and goForward wait for the navigation to settle, so they get the same
// arrangement navigate has: the caller's budget goes to the extension as its
// in-page timeout, and the transport waits that plus the slack.
//
// They did not, and the extension's own fallback for a history move is the
// 30-second navigation budget — while the transport gave up at the caller's
// default of 10. So on a slow history navigation the route was removed before
// the answer arrived, the agent was told "timeout: no response for command
// goBack" for a navigation that had succeeded, and the router never recorded
// the landing, leaving tabHost on the site the agent had just left. Before the
// handlers waited at all this race could not happen; waiting without telling
// the transport is what created it.
func (s *MCPServer) executeGoBack(ctx context.Context, req *mcp.CallToolRequest, args tabIDTimeoutArgs) (*mcp.CallToolResult, any, error) {
	budget := s.commandTimeout(args.TimeoutMS)
	return s.runMessageTool(ctx, req, "go_back", commandSpec{
		name:   "goBack",
		tabID:  args.TabID,
		params: waitParams{Timeout: int(budget.Milliseconds()), TabID: args.TabID},
		budget: budget,
	}, args.TimeoutMS, "Go back failed", "Went back", nil)
}

func (s *MCPServer) executeGoForward(ctx context.Context, req *mcp.CallToolRequest, args tabIDTimeoutArgs) (*mcp.CallToolResult, any, error) {
	budget := s.commandTimeout(args.TimeoutMS)
	return s.runMessageTool(ctx, req, "go_forward", commandSpec{
		name:   "goForward",
		tabID:  args.TabID,
		params: waitParams{Timeout: int(budget.Milliseconds()), TabID: args.TabID},
		budget: budget,
	}, args.TimeoutMS, "Go forward failed", "Went forward", nil)
}

func (s *MCPServer) executeRefresh(ctx context.Context, req *mcp.CallToolRequest, args tabIDTimeoutArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "refresh", commandSpec{
		name:   "refresh",
		tabID:  args.TabID,
		params: tabParams{TabID: args.TabID},
	}, args.TimeoutMS, "Refresh failed", "Refreshed", nil)
}

// --- Tabs ---

func (s *MCPServer) executeTabNew(ctx context.Context, req *mcp.CallToolRequest, args tabNewArgs) (*mcp.CallToolResult, any, error) {
	// Pointers + omitempty drop absent optionals from the wire, matching the
	// TS tools' `undefined` handling.
	return s.runMessageTool(ctx, req, "tab_new", commandSpec{
		name: "tab:new",
		params: tabNewParams{
			URL:    args.URL,
			Active: args.Active,
		},
	}, args.TimeoutMS, "tab:new failed", "New tab opened", nil)
}

func (s *MCPServer) executeTabClose(ctx context.Context, req *mcp.CallToolRequest, args tabIDTimeoutArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "tab_close", commandSpec{
		name:   "tab:close",
		tabID:  args.TabID,
		params: tabParams{TabID: args.TabID},
	}, args.TimeoutMS, "tab:close failed", fmt.Sprintf("Tab %d closed", args.TabID), nil)
}

func (s *MCPServer) executeTabSwitch(ctx context.Context, req *mcp.CallToolRequest, args tabIDTimeoutArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "tab_switch", commandSpec{
		name:   "tab:switch",
		tabID:  args.TabID,
		params: tabParams{TabID: args.TabID},
	}, args.TimeoutMS, "tab:switch failed", fmt.Sprintf("Switched to tab %d", args.TabID), nil)
}

// --- Interaction ---

func (s *MCPServer) executeClick(ctx context.Context, req *mcp.CallToolRequest, args selectorTabArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "click", commandSpec{
		name:   "click",
		tabID:  args.TabID,
		params: selectorTabParams{DOMGuard: args.guard(), Selector: args.Selector, TabID: args.TabID},
	}, args.TimeoutMS, "Click failed", fmt.Sprintf("Clicked %s", args.Selector), appendPostActionFacts)
}

// postActionFactsLine shows the post-action facts the extension read in the
// page at response time (ADR-0067). They report what the page looked like,
// never whether the action worked or the result is correct; an extension
// response without them keeps the plain acknowledgement.
func postActionFactsLine(text string, facts core.PostActionFacts, valueReadBack *bool) string {
	var rendered []string
	if facts.URLChanged != nil {
		rendered = append(rendered, fmt.Sprintf("url_changed: %t", *facts.URLChanged))
	}
	if facts.TargetIntact != nil {
		rendered = append(rendered, fmt.Sprintf("target_intact: %t", *facts.TargetIntact))
	}
	if valueReadBack != nil {
		rendered = append(rendered, fmt.Sprintf("value_read_back: %t", *valueReadBack))
	}
	if len(rendered) == 0 {
		return text
	}
	return text + "\n" + strings.Join(rendered, ", ")
}

// appendPostActionFacts decodes the fact fields shared by click, type and
// select — unknown result fields (`clicked`, `typed`, `selected`) are ignored
// — and appends them after the acknowledgement. An older extension response
// without the fields yields a nil pointer, so the line is omitted.
func appendPostActionFacts(text string, data json.RawMessage) string {
	var facts struct {
		core.PostActionFacts
		core.ValueReadbackFact
	}
	if len(data) == 0 || json.Unmarshal(data, &facts) != nil {
		return text
	}
	return postActionFactsLine(text, facts.PostActionFacts, facts.ValueReadBack)
}

func (s *MCPServer) executeType(ctx context.Context, req *mcp.CallToolRequest, args typeArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "type", commandSpec{
		name:  "type",
		tabID: args.TabID,
		params: typeParams{
			DOMGuard: args.guard(),
			Selector: args.Selector,
			Text:     args.Text,
			Submit:   args.Submit,
			TabID:    args.TabID,
		},
	}, args.TimeoutMS, "Type failed", fmt.Sprintf("Typed into %s", args.Selector), appendPostActionFacts)
}

func (s *MCPServer) executeSelect(ctx context.Context, req *mcp.CallToolRequest, args selectArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "select", commandSpec{
		name:  "select",
		tabID: args.TabID,
		params: selectParams{
			DOMGuard: args.guard(),
			Selector: args.Selector,
			Value:    args.Value,
			TabID:    args.TabID,
		},
	}, args.TimeoutMS, "Select failed", fmt.Sprintf("Selected %s in %s", args.Value, args.Selector), appendPostActionFacts)
}

func (s *MCPServer) executeScroll(ctx context.Context, req *mcp.CallToolRequest, args scrollArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "scroll", commandSpec{
		name:  "scroll",
		tabID: args.TabID,
		params: scrollParams{
			DOMGuard: args.guard(),
			Selector: args.Selector,
			X:        args.X,
			Y:        args.Y,
			TabID:    args.TabID,
		},
	}, args.TimeoutMS, "Scroll failed", fmt.Sprintf("Scrolled to (%d, %d)", args.X, args.Y), nil)
}

func (s *MCPServer) executeHover(ctx context.Context, req *mcp.CallToolRequest, args selectorTabArgs) (*mcp.CallToolResult, any, error) {
	return s.runMessageTool(ctx, req, "hover", commandSpec{
		name:   "hover",
		tabID:  args.TabID,
		params: selectorTabParams{DOMGuard: args.guard(), Selector: args.Selector, TabID: args.TabID},
	}, args.TimeoutMS, "Hover failed", fmt.Sprintf("Hovered %s", args.Selector), nil)
}

// --- Waits ---

// transportTimeout is how long the control plane waits for a command's
// response. Normally that is the caller's timeout_ms; for the wait commands
// it is the in-page budget plus waitSlack, so the content script's rejection
// reaches the agent before the control plane gives up on it.
func transportTimeout(s *MCPServer, spec commandSpec, timeoutMS *int) time.Duration {
	if spec.budget > 0 {
		return spec.budget + core.InPageTimeoutSlack
	}
	return s.commandTimeout(timeoutMS)
}

func (s *MCPServer) executeWaitElement(ctx context.Context, req *mcp.CallToolRequest, args selectorTabArgs) (*mcp.CallToolResult, any, error) {
	budget := s.commandTimeout(args.TimeoutMS)
	return s.runMessageTool(ctx, req, "wait_element", commandSpec{
		name:  "wait:element",
		tabID: args.TabID,
		params: waitParams{
			DOMGuard: args.guard(),
			Selector: &args.Selector,
			Timeout:  int(budget.Milliseconds()),
			TabID:    args.TabID,
		},
		budget: budget,
	}, args.TimeoutMS, "Wait element failed", fmt.Sprintf("Element %s found", args.Selector), nil)
}

func (s *MCPServer) executeWaitNavigation(ctx context.Context, req *mcp.CallToolRequest, args tabIDTimeoutArgs) (*mcp.CallToolResult, any, error) {
	budget := s.commandTimeout(args.TimeoutMS)
	return s.runMessageTool(ctx, req, "wait_navigation", commandSpec{
		name:   "wait:navigation",
		tabID:  args.TabID,
		params: waitParams{Timeout: int(budget.Milliseconds()), TabID: args.TabID},
		budget: budget,
	}, args.TimeoutMS, "Wait navigation failed", "Navigation complete", nil)
}
