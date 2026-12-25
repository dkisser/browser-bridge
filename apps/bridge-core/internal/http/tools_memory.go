// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"browser-bridge/internal/memory"
)

// The memory tools are the pull half of memory recall (ADR-0039, ADR-0064).
// They are read-only by construction: the store's write paths — guides and
// routines — are human-initiated and stay behind the CLI, because ADR-0028
// argues that a model writing a file which then rides every later visit's
// context is an indirect prompt-injection persistence channel, and the review
// that argument asks for happens at the moment of writing.
//
// Two properties separate these from every other tool here. They do not go
// through dispatch, and that is not a shortcut: dispatch asks the store for a
// site note, and a tool that spent it would leave the browsing tools with
// nothing. And they do not touch the router, so they never reach the
// extension's policy gate (ADR-0006) — which is why they carry no tab_id and
// no timeout_ms.

// memoryListArgs — memory_list takes no input. The type exists so the handler
// has the same shape as every other one; the schema is the closed empty object.
type memoryListArgs struct{}

// memoryShowArgs mirrors `bridge memory show <host> [url]`: the rendered pull
// is the default because that is what an agent reads, and raw is the machine
// view for the one caller that has to reason over the entries rather than read
// them.
//
// The url is the one the agent observed — the url a snapshot reports. It is
// what narrows the pull to one Page View (ADR-0064). Without it the pull
// returns every strategy for the host, labelled as matched to no page.
type memoryShowArgs struct {
	Host string `json:"host"`
	URL  string `json:"url,omitempty"`
	Raw  bool   `json:"raw,omitempty"`
}

// memoryListResult is the shape memory_list answers with. An object rather than
// the bare array `bridge memory list --json` prints, because this tool has to
// be able to say "these N card files will not parse" without making its own
// output unparseable — and the installer-side answer to that is not to append
// prose after the closing bracket.
type memoryListResult struct {
	Hosts []memoryListRow `json:"hosts"`
	// Unreadable names the card files that exist and do not parse. Always
	// present, empty when there are none, so a caller can branch on the key
	// rather than on whether it happens to be there.
	Unreadable []string `json:"unreadable"`
	// Truncated is nil unless the list was capped, so a caller can tell "that
	// is all of them" from "that is a prefix" without counting.
	Truncated *memoryListTruncated `json:"truncated,omitempty"`
}

// memoryListTruncated says how many rows the cap dropped.
type memoryListTruncated struct {
	Dropped int `json:"dropped"`
}

// maxMemoryListRows caps the listing. Every other read in this package has a
// budget — the pull trims to DefaultPullTokens, the guide truncates at
// MaxGuideBytes — because all of them ride into an agent's context on a path
// the skill mandates. A store accumulates one card per host a daemon has ever
// visited, so an uncapped list is the one read here that can grow without
// bound, and it grows in exactly the direction of crowding out the browser
// state the agent asked for it to help with.
const maxMemoryListRows = 50

// memoryListRow is the same row `bridge memory list --json` emits, so an agent
// that learned one interface is not re-learning the shape on the other.
//
// The count is named after what it counts: the read strategies the host has.
// "Knowledge" is the umbrella — it covers the human-written site guide as
// well, and the guide is not in this number (GLOSSARY.md).
type memoryListRow struct {
	Host       string `json:"host"`
	Revision   int    `json:"revision"`
	UpdatedAt  string `json:"updatedAt"`
	Strategies int    `json:"strategies,omitempty"`
}

func (s *MCPServer) executeMemoryList(_ context.Context, _ *mcp.CallToolRequest, _ memoryListArgs) (*mcp.CallToolResult, any, error) {
	reader, unavailable := s.memoryReader("memory_list")
	if unavailable != nil {
		return unavailable, nil, nil
	}
	hosts := reader.ListHosts()
	rows := make([]memoryListRow, 0, len(hosts))
	unreadable := make([]string, 0, len(hosts))
	var truncated *memoryListTruncated
	for _, h := range hosts {
		card, err := reader.ReadCard(h)
		if err != nil {
			// Collected, not skipped. Dropping it silently made an empty result
			// mean two things at once — nothing learned, and everything broken —
			// and an agent reading "No site cards yet" would drive a site from
			// scratch that the bridge has in fact been learning. memory_show
			// reports the same condition with the parse error; this reports it
			// as the names it is here.
			unreadable = append(unreadable, h)
			continue
		}
		if card == nil {
			continue
		}
		rows = append(rows, memoryListRow{
			// The key the card was found under, not card.Host. ListHosts derives
			// it from the filename, which is the store's own key — a card whose
			// host field is empty or stale would otherwise produce a row naming
			// a host that memory_show then reports as never learned, which is the
			// list-and-show disagreement this tool exists to avoid.
			Host:      h,
			Revision:  card.Revision,
			UpdatedAt: memory.FormatMs(card.UpdatedAtMs),
			// The count is the number of strategies the host can serve,
			// which is what the landing's pointer counts too. The raw
			// number of entries would include the retired and the
			// unusable ones, so a host whose entries are all retired
			// would list a number the pull cannot deliver.
			Strategies: memory.StrategyCount(card),
		})
	}
	if len(rows) == 0 && len(unreadable) == 0 {
		return toolText("No strategies yet. Drive a site and read a scoped target — a strategy is earned by an explicit success report."), nil, nil
	}

	// An object, always, not an array with a caveat appended after the closing
	// bracket: appending prose to JSON makes it unparseable exactly when there
	// is something to report, so the caller that most needs the data is the one
	// that cannot get it. `unreadable` is the sibling field that carries the
	// caveat in a form a parser survives.
	if len(rows) > maxMemoryListRows {
		dropped := len(rows) - maxMemoryListRows
		rows = rows[:maxMemoryListRows]
		truncated = &memoryListTruncated{Dropped: dropped}
	}

	out, err := json.MarshalIndent(memoryListResult{Hosts: rows, Unreadable: unreadable, Truncated: truncated}, "", "  ")
	if err != nil {
		return toolError("memory_list", err.Error()), nil, nil
	}
	return toolText(string(out)), nil, nil
}

func (s *MCPServer) executeMemoryShow(_ context.Context, _ *mcp.CallToolRequest, args memoryShowArgs) (*mcp.CallToolResult, any, error) {
	reader, unavailable := s.memoryReader("memory_show")
	if unavailable != nil {
		return unavailable, nil, nil
	}
	// Normalised the way `bridge memory show` normalises, and it has to be the
	// *same* way: this tool is documented as that command's MCP equivalent, and
	// a caller holding a URL from pageinfo would otherwise be told a host the
	// bridge has strategies for has never been learned. An empty result here
	// is indistinguishable from a miss, which is the worst shape a wrong
	// answer can take (memory.Host: "one rule, one place").
	host := memory.Host(strings.TrimSpace(args.Host))
	if host == "" {
		return toolError("memory_show", fmt.Sprintf("%q is not a host name", args.Host)), nil, nil
	}

	pull, err := reader.Pull(host, args.URL)
	if err != nil {
		return toolError("memory_show", err.Error()), nil, nil
	}
	// A guide can legitimately arrive before any traffic has earned a strategy
	// — guides are written at a human's request while strategies are earned —
	// so it is read before the pull is judged empty, and printed on its own
	// when the pull is empty (ADR-0033).
	//
	// A guide that will not read is a warning and not a failure, and the CLI
	// said so first: the strategies are what this tool exists for and they
	// have already been read, so throwing them away over a file the human
	// wrote would make the two documented-equivalent interfaces disagree about
	// whether a learned host still has anything.
	guide, guideErr := reader.ReadGuide(host)

	if args.Raw {
		return toolText(rawPullJSON(host, pull, guidePathOf(reader, host, guide), guideErr)), nil, nil
	}

	var b strings.Builder
	b.WriteString(memory.RenderPull(pull))
	if guide != "" {
		// The same header the CLI's printGuide writes, including the
		// "page wins" clause. ADR-0028's whole argument is that a guide can be
		// poisoned by page content and the live page has to win; on this path —
		// the one ADR-0039 makes the mandated recall — that sentence is the
		// only place the rule is stated, and a surface documented as
		// equivalent to `bridge memory show` must not carry less of it.
		fmt.Fprintf(&b, "\n[site guide] %s — %s (human-curated; where it disagrees with the live page, the page wins)\n%s\n",
			host, reader.GuidePath(host), guide)
	}
	if guideErr != nil {
		fmt.Fprintf(&b, "\nWarning: the guide for %s exists but will not read: %v\n", host, guideErr)
	}
	return toolText(strings.TrimRight(b.String(), "\n")), nil, nil
}

func guidePathOf(reader MemoryReader, host, guide string) string {
	if guide == "" {
		return ""
	}
	return reader.GuidePath(host)
}

// rawPullJSON is the machine view of a pull.
//
// The guide's *path* travels and its prose does not: raw exists to be piped,
// and a guide is unbounded human prose (MaxGuideBytes of it). The guide's
// failure travels inside the JSON rather than as trailing prose, because
// appending prose to JSON makes it unparseable exactly when there is
// something to report.
func rawPullJSON(host string, pull memory.PullResult, guidePath string, guideErr error) string {
	type payload struct {
		Host string            `json:"host"`
		Pull memory.PullResult `json:"pull"`
		// GuidePath is where the human-written guide lives, when there is one.
		GuidePath string `json:"guidePath,omitempty"`
		// GuideError is set when the guide file exists and will not read, which
		// is not the same as there being no guide.
		GuideError string `json:"guideError,omitempty"`
	}
	p := payload{Host: host, Pull: pull, GuidePath: guidePath}
	if guideErr != nil {
		p.GuideError = guideErr.Error()
	}
	out, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Sprintf(`{"host": %q, "error": %q}`, host, err.Error())
	}
	return string(out)
}

// memoryReader returns the store or the tool error explaining its absence.
// Self-learning is optional (app.go comes up without it when the store will not
// open), and a tool that failed with "no such method" would be a worse answer
// than one that says the feature is off.
func (s *MCPServer) memoryReader(toolName string) (MemoryReader, *mcp.CallToolResult) {
	if s.memories == nil {
		// Named for the tool that was called, not for this package. The error
		// text is "Tool '<name>' execution failed", and a client keying off
		// that name should never see one that is not in tools/list.
		return nil, toolError(toolName, "self-learning is disabled on this control plane — no strategies are being recorded or served")
	}
	return s.memories, nil
}
