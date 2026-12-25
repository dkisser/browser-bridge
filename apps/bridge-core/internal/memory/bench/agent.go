// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package bench

import (
	"fmt"
	"strings"

	"browser-bridge/internal/core"
	"browser-bridge/internal/memory"
)

// The agent here is a script, not a model, and the distinction decides what the
// numbers mean. It is written to be *reasonable*, not to be good: it follows the
// protocol ADR-0003 sets out and is given no site-specific knowledge at all.
//
//  1. Snapshot first. It never reads a selector it has not seen in a snapshot.
//  2. Address elements by the refs a snapshot hands out, or by the class the
//     snapshot shows — a class survives a re-render where a ref does not, and
//     it is the only handle a stored strategy can be written in (ADR-0063).
//  3. When the tree cannot answer the question — and on this page it cannot,
//     because the subjects are not in the tree — it reads the containers one by
//     one until one of them returns the text it was after.
//
// The two arms differ in one thing only: whether the agent pulls the store's
// read strategies before it starts, and whether it reports what it read back to
// the store afterwards (ADR-0064). Everything else — the candidates it
// considers, the order it tries them in, the fallback it reaches for — is the
// same code.
//
// That is the point of the design, and it is why the numbers can be believed.
// The score is the number of calls the attempt cost, because that is the thing
// an agent operator actually feels. A read of the *wrong* container is not
// rejected — it succeeds, returns the wrong text, and leaves the agent exactly
// where it started — so scoring only rejections would make that free, both arms
// would come out at zero, and the benchmark would report no difference on a
// page built specifically to have one.

// The purposes are generic on purpose. A strategy's purpose says what kind of
// read it performs, never what it read: ADR-0063 refuses a purpose that
// carries a name, an account or an id, and the store would reject a candidate
// whose purpose did.
//
// They are also the only handle a pull gives an agent for choosing between
// strategies. The pull answers with a list of read strategies; each carries its
// selector, its purpose and the conditions it needs, and the purpose is the
// one of those that says what the strategy is *for*. An agent that wants to
// read the message list and is handed a strategy labelled "Read the message
// list" knows what to do with it.
const (
	purposeMessageList = "Read the message list"
	purposeToolbar     = "Read the toolbar"
)

// Tasks are the three shapes the ADR-0002/0003 Gmail incidents took: read a
// specific message, change a specific message's state, and read something only
// the message body holds.
//
// The third is the one that exercises the per-row path. "Open the message
// titled X" is a per-row action, and this page's per-row controls are unnamed
// and its subjects are not in the tree, so an agent that wants to address the
// message directly has nothing to address it with and reaches for a selector.
// A strategy for the message list does not remove this — it answers *which*
// container holds the mail, not which row.
func Tasks() []Task {
	return []Task{
		{
			Name: "read the subject of a named message",
			Run: func(s *Session) bool {
				return s.solve(goal{Kind: wantRead, Subject: "Quarterly report", Purpose: purposeMessageList})
			},
		},
		{
			Name: "mark a named message as read",
			Run: func(s *Session) bool {
				// "Re: invoice 4471" is row 2, and row 2 is in the fixture's
				// unread set. The subject this used to name, "Welcome aboard",
				// is row 3 — which is *not* unread, so the success check
				// "!Unread[idx]" was already true before the click and the task
				// reported success for any run that reached the click. One of the
				// numbers in the baseline table was measuring nothing, and it
				// measured it the way that flatters the memory.
				return s.solve(goal{Kind: wantMarkRead, Subject: "Re: invoice 4471", Purpose: purposeMessageList})
			},
		},
		{
			Name: "open a message and read its body",
			Run: func(s *Session) bool {
				return s.solve(goal{Kind: wantOpen, Subject: "Standup notes", Purpose: purposeMessageList})
			},
		},
		{
			// The control case, and it is in the table on purpose. The
			// toolbar is closer to the top of the page than the message list
			// is, so finding it costs fewer calls to begin with — and the
			// bound on the claim is now that a pull saves *rediscovery*, so a
			// task that needs less rediscovery has less to save. A benchmark
			// that only ran tasks the pull wins would have hidden that.
			Name: "find the Snooze control",
			Run: func(s *Session) bool {
				return s.solve(goal{Kind: wantControl, Label: "Snooze", Purpose: purposeToolbar})
			},
		},
	}
}

type goalKind int

const (
	wantRead goalKind = iota
	wantMarkRead
	wantOpen
	wantControl
)

type goal struct {
	Kind    goalKind
	Subject string
	Label   string
	// Purpose is the generic purpose a strategy for this goal would carry.
	// It is what the agent matches a pulled strategy against.
	Purpose string
}

// solve is the whole agent. Everything the store can change happens in
// useStrategy; everything after it is the same in both arms.
func (s *Session) solve(g goal) bool {
	snap := s.pendingSnapshot()
	if snap == "" {
		snap, _, _ = s.Site.Snapshot()
	}

	// The pull comes first. It is the only way site knowledge reaches an
	// agent now (ADR-0064): a snapshot returns observation, and the store is
	// asked, not told.
	text, ok := s.useStrategy(g)
	if !ok {
		// The guess comes when the goal is a per-row action, because that is
		// the order a real agent tries: address the thing directly, and fall
		// back to walking the page only when the page refuses. A strategy for
		// the message list does not remove this — it says which container
		// holds the mail, not which row.
		if g.Kind == wantOpen {
			sel := s.guessSelector(g.Subject)
			found, out := s.Site.Resolve(sel)
			s.spend("gettext", sel, found, out)
		}
		text, ok = s.findContainer(g, snap)
	}
	if !ok {
		return false
	}
	if !strings.Contains(text, g.needle()) {
		return false
	}
	switch g.Kind {
	case wantRead:
		return true
	case wantControl:
		// Locating the control *is* the task. There is no row to act on and
		// nothing left to read.
		return true
	case wantMarkRead, wantOpen:
		idx := s.Site.RowIndexOf(g.Subject)
		if idx < 0 {
			return false
		}
		// The row is found by counting: the subjects are not in the tree, so
		// the index the text gave is matched against the Nth row. That is
		// arithmetic a disciplined agent can do, not knowledge it lacks.
		rowRef := s.rowRef(idx, snap)
		if rowRef == "" {
			return false
		}
		if ok := s.Site.Click(rowRef); !ok {
			s.spend("click", rowRef, false, "")
			return false
		}
		s.spend("click", rowRef, true, "")
		if g.Kind == wantMarkRead {
			return !s.Site.Unread[idx]
		}
		// Opening is not the task; reading what the click revealed is.
		_, body := s.Site.Resolve(rowRef)
		s.spend("gettext", rowRef, true, body)
		return s.Site.Opened() == idx && strings.Contains(body, g.Subject)
	}
	return false
}

func (g goal) needle() string {
	if g.Kind == wantControl {
		return g.Label
	}
	return g.Subject
}

// guessSelector is the fallback a disciplined agent reaches for when the tree
// does not name the thing it wants: a selector describing it.
//
// It is a *value-bearing* selector, and the fixture refuses it — which is the
// ADR-0002 incident, and the most expensive single move in the whole fixture.
func (s *Session) guessSelector(subject string) string {
	return "[data-message-subject=\"" + subject + "\"]"
}

// useStrategy asks the store what it knows about this page and acts on the
// answer.
//
// Three rules, and each one is a rule the pull itself imposes:
//
//   - Only strategies whose purpose matches the goal are used. The purpose is
//     the only thing on a strategy that says what it is for.
//   - Only strategies whose conditions hold on the page in hand are used. A
//     pull checks nothing against a page — it reads the store — so the
//     conditions it lists are requirements, not confirmations.
//   - The strategies are tried in the order the pull returned them.
//
// A strategy that is tried and does not answer is reported back as invalid.
// That is not bookkeeping: it is the only way the store learns that a strategy
// has gone stale, and the only way a stale strategy ever stops being offered.
func (s *Session) useStrategy(g goal) (string, bool) {
	if s.Memory == nil {
		return "", false
	}
	res, err := s.Memory.Pull(s.Site.Host, s.Site.URL())
	if err != nil {
		return "", false
	}
	s.pulled = res
	if len(res.Strategies) > 0 {
		s.strategyOffered = true
	}
	landmarks := s.Site.Landmarks()
	for _, st := range res.Strategies {
		if st.Purpose != g.Purpose {
			continue
		}
		if st.Landmarks != "" && st.Landmarks != landmarks {
			// The page is not the one the strategy was learned under.
			continue
		}
		if text, ok := s.readStrategy(st, g); ok {
			return text, true
		}
	}
	return "", false
}

// readStrategy executes one pulled strategy.
//
// The command goes out with the recall id and nothing else, exactly as an
// agent would issue it, and the store binds the selector to it — the daemon
// does that in the router (core.Router.prepareKnowledge), and doing it here is
// what keeps the harness honest about which selector was used.
func (s *Session) readStrategy(st memory.StrategyAt, g goal) (string, bool) {
	cmd := core.CommandPayload{
		Command: st.Command,
		TabID:   s.tabID(),
		Params:  map[string]any{"recallId": st.RecallID},
	}
	if err := s.Memory.Bind(&cmd); err != nil {
		return "", false
	}
	selector, _ := cmd.Params["selector"].(string)
	if selector == "" {
		return "", false
	}
	found, out := s.Site.Resolve(selector)
	s.spend(cmd.Command, selector, found, out)
	// The outcome is decided by whether the strategy answered, not by whether
	// its selector resolved. A strategy that resolves to the wrong container is
	// wrong or stale, and filing it as a success would verify it — promoting
	// the very thing the benchmark exists to catch. It is filed as an invalid
	// instead, which is what demotes it in the store.
	answered := found && strings.Contains(out, g.needle())
	outcome := "invalid"
	if answered {
		outcome = "success"
	}
	s.report(cmd, selector, found, out, g, outcome)
	if answered {
		s.strategyUsed = true
		return out, true
	}
	return "", false
}

// findContainer is the rediscovery path: the containers of the page, in the
// order the snapshot lists them, read one by one until one of them answers.
//
// It is the same code in both arms and it is what the memory arm is measured
// against. A strategy removes the need for it, not the need for the page.
func (s *Session) findContainer(g goal, snap string) (text string, ok bool) {
	if s.read == nil {
		s.read = map[string]bool{}
	}
	for _, c := range s.candidatesFor(snap) {
		if s.exhausted() {
			return "", false
		}
		target := c.target()
		if s.read[target] {
			continue // already paid for on this attempt
		}
		s.read[target] = true
		found, out := s.Site.Resolve(target)
		s.spend("gettext", target, found, out)
		if !found {
			continue
		}
		if strings.Contains(out, g.needle()) {
			s.noteRef = target
			// This read is the evidence a strategy is learned from: the
			// selector is structural, so the store can keep it.
			s.report(core.CommandPayload{
				Command: "gettext",
				TabID:   s.tabID(),
				Params:  map[string]any{"selector": target},
			}, target, true, out, g, "success")
			return out, true
		}
	}
	return "", false
}

// candidate is one container worth reading.
type candidate struct {
	ref   string
	class string
	role  string
	name  string
}

// target is how the agent addresses the container.
//
// The class comes first when the snapshot shows one, because that is the
// handle a strategy can be stored in: an @eN ref is bound to one document and
// the store refuses it (ADR-0063's ref_selector).
func (c candidate) target() string {
	if c.class != "" {
		return "." + c.class
	}
	return c.ref
}

// candidatesFor returns the containers to try, best guess first.
//
// The page's own containers are all of them. A pulled strategy does not
// replace this list, it is tried before it: the moment a site is redesigned,
// a stored strategy stops resolving, and an agent that treated the store as
// the whole list would read nothing, find nothing and give up — spending fewer
// calls than before and *failing*, which is strictly worse than having no
// memory at all.
func (s *Session) candidatesFor(snap string) []candidate {
	return s.treeCandidates(snap)
}

// treeCandidates is discipline on its own: every addressable container in the
// rendered page, in the order it appears.
func (s *Session) treeCandidates(snap string) []candidate {
	var out []candidate
	for _, n := range parseNodes(snap) {
		switch n.role {
		case "list", "toolbar", "region", "complementary", "navigation", "contentinfo", "generic":
			out = append(out, candidate{ref: "@" + n.ref, class: n.class, role: n.role, name: n.name})
		}
	}
	return out
}

// rowRef is the i-th row in the rendered page. Counting is arithmetic, not site
// knowledge, so it is done the same way in both arms.
func (s *Session) rowRef(i int, snap string) string {
	n := 0
	for _, node := range parseNodes(snap) {
		if node.role != "row" {
			continue
		}
		if n == i {
			return "@" + node.ref
		}
		n++
	}
	return ""
}

// node is one line of the rendered Pseudo-tree.
type node struct {
	role  string
	name  string
	ref   string
	class string
}

func parseNodes(snap string) []node {
	var out []node
	for _, line := range strings.Split(snap, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		// A ref is the marker that a line is an addressable node. The
		// Page: header and the dropped text runs have none.
		if !strings.Contains(trimmed, "@") {
			continue
		}
		role := trimmed
		if i := strings.IndexAny(trimmed, " ["); i >= 0 {
			role = trimmed[:i]
		}
		name := ""
		if i := strings.Index(trimmed, " ["); i >= 0 {
			if j := strings.LastIndex(trimmed, "]"); j > i {
				name = trimmed[i+2 : j]
			}
		}
		ref := ""
		if i := strings.LastIndex(trimmed, " @"); i >= 0 {
			ref = strings.TrimSpace(trimmed[i+2:])
		}
		if ref == "" {
			continue
		}
		out = append(out, node{role: role, name: name, ref: ref, class: parseAttrs(trimmed)["class"]})
	}
	return out
}

// parseAttrs reads the key="value" attributes a snapshot line carries.
//
// The real renderer emits them (packages/shared/src/snapshot.ts, formatAttrs),
// and the class is the one that matters here: it is what the agent writes a
// strategy in.
func parseAttrs(line string) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(line); i++ {
		if line[i] != '=' || i+1 >= len(line) || line[i+1] != '"' {
			continue
		}
		j := i - 1
		for j >= 0 && line[j] != ' ' {
			j--
		}
		key := line[j+1 : i]
		if key == "" {
			continue
		}
		end := strings.IndexByte(line[i+2:], '"')
		if end < 0 {
			continue
		}
		out[key] = line[i+2 : i+2+end]
		i = i + 2 + end
	}
	return out
}

// fmtID is a small helper for the synthetic identities the observation carries.
func fmtID(prefix string, n int) string { return fmt.Sprintf("%s-%d", prefix, n) }
