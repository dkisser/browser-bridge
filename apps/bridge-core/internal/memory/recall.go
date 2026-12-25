// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"fmt"
	"strings"
	"time"
)

// A pull is the only way memory reaches an agent (ADR-0064). It renders the
// store's read strategies for one Page View, and it says two things about
// them that matter more than the strategies themselves: where they came from
// (the store, not the page in front of the agent) and that their conditions
// have not been checked against anything.
//
// The injection this file used to render is gone. A card arrived inside a
// result the agent was about to trust, which made a stored claim about a site
// indistinguishable from an observation of the page — and the card's three
// tiers had exactly one consumer between them, which was this renderer.

// PullLabel opens a pull's rendering. It is a label rather than prose so a
// reader can tell a stored claim apart from the tool's own output.
const PullLabel = "learned read strategies"

// DefaultPullTokens bounds one pull's rendering.
//
// The old budgets were injection budgets: three tips and 1200 characters, both
// sized for text that arrived uninvited inside another tool's result. A pull
// is an explicit request, so its bound is its own, and it is generous enough
// for a host's whole strategy list to survive it. What it is not is
// unbounded — the strategies are capped per host, and a host at its cap
// would otherwise hand back a page of text to an agent that asked for one
// page's worth.
const DefaultPullTokens = 1200

// RenderPull renders a pull for a reader that is not parsing JSON.
//
// The two labels it always prints are the point of the whole change: these
// strategies were read from the store, and their conditions are unverified.
// A strategy whose conditions have not been checked against a page is a
// hypothesis, and the reader has to be able to tell it from a fact.
func RenderPull(res PullResult) string {
	var b strings.Builder
	if res.Matched {
		fmt.Fprintf(&b, "%s for %s (host %s) — conditions are unverified: nothing here was checked against a page.\n",
			PullLabel, res.View, res.Host)
	} else {
		fmt.Fprintf(&b, "%s for %s — matched to no page: no url was given, so none of these are scoped to a page you are on. Conditions are unverified.\n",
			PullLabel, res.Host)
	}
	for _, s := range res.Strategies {
		fmt.Fprintf(&b, "  - [%s] %s — %s %s\n", s.Status, s.Purpose, s.Command, s.Selector)
		if s.RecallID != "" {
			fmt.Fprintf(&b, "      recall_id: %s\n", s.RecallID)
		}
		var cond []string
		if s.View != "" {
			cond = append(cond, "path="+s.View)
		}
		if s.Landmarks != "" {
			cond = append(cond, "landmarks="+s.Landmarks)
		}
		if len(cond) > 0 {
			fmt.Fprintf(&b, "      conditions (unverified): %s\n", strings.Join(cond, " "))
		}
		if s.LastAdoptedAtMs > 0 {
			fmt.Fprintf(&b, "      last adopted: %s\n", FormatMs(s.LastAdoptedAtMs))
		}
	}
	if res.Note != "" {
		fmt.Fprintf(&b, "  %s\n", res.Note)
	}
	out := strings.TrimRight(b.String(), "\n")
	if estimateTokens(out) <= DefaultPullTokens {
		return out
	}
	// The bound bites, and it says so. A silently shortened list reads as
	// "these are all of them", and the strategies that fell off the end are
	// exactly the ones a reader would have wanted to see.
	lines := strings.Split(out, "\n")
	for len(lines) > 2 && estimateTokens(strings.Join(lines, "\n")) > DefaultPullTokens {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n") + "\n  (list truncated to fit the pull budget — pull without a url to see every strategy for this host)"
}

// estimateTokens is a deliberately cheap approximation. Latin text runs about
// four characters to a token; a CJK character is close to one token on its own.
// This is used only to enforce a budget, so being within a few percent is
// fine — being predictable is what matters, since an estimator that drifts
// between runs would make the cap untestable.
func estimateTokens(s string) int {
	tokens := 0
	asciiRun := 0
	flush := func() {
		tokens += asciiRun / 4
		asciiRun = 0
	}
	for _, r := range s {
		if r < 0x80 {
			asciiRun++
			continue
		}
		flush()
		tokens++
	}
	flush()
	return tokens
}

// FormatMs renders a millisecond timestamp for a provenance line. Local time
// because every reader of these lines is a person or an agent looking at the
// same machine the control plane runs on, and the answer to "how long ago was
// that" is a wall-clock reading.
//
// Exported because the MCP memory tools print timestamps beside this one — a
// strategy's last-adopted time and the page it was scoped to — and two
// formatters that were meant to agree is the same duplication that a shared
// renderer was extracted to end.
func FormatMs(ms int64) string {
	if ms == 0 {
		return "-"
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}
