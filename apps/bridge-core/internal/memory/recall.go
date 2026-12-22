// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"fmt"
	"strings"
	"time"
)

// Recall is ADR-0019: the card goes back to the agent in-band, on the result of
// the call that lands it on a known host, labelled so the agent can tell
// learned site knowledge from something the tool itself said.
//
// The two things that keep this cheap are both here. The injection rides on a
// result that already exists, so a wrong card costs tokens and never fails a
// command. And verification is free, because the resolve function is handed the
// snapshot the agent was going to take anyway.

// InjectionLabel is the marker the card is appended under. It is deliberately a
// label rather than prose: the agent has to be able to tell this apart from the
// tool's own output, because the card is a claim about a site that may be out
// of date, not a fact about this page.
const InjectionLabel = "learned site patterns"

// DefaultInjectTokens is the hard cap from ADR-0019. Past a few hundred tokens
// the injection costs more context than the card saves, so the tiers are
// trimmed in reverse order of trust: procedures (weakest signal) go first, then
// failures, and the site map is kept because it is the only tier that needs no
// success signal to be true.
const DefaultInjectTokens = 400

// RenderOptions controls one rendering. Resolver is the fingerprint check: give
// it the snapshot that was fetched anyway and each entry reports the ref it
// resolves to *now*, or nothing at all.
type RenderOptions struct {
	Offline   bool
	MaxTokens int
	BrowserID string
	Resolver  func(Predicate) (string, bool)
	// Compressed prefers the ADR-0022 model view when one exists.
	Compressed bool
	// OnlyMap renders just the site map, for the second injection point. The
	// landing already said what failed and what worked, moments earlier and in
	// the same task, so repeating it on the snapshot is tokens spent saying the
	// same thing twice.
	OnlyMap bool
	// PageNote names the page a Resolver resolved against. Empty means "the page
	// in hand", which is true of every injection: the resolver is a digest the
	// control plane just fetched, so the default header can claim it.
	//
	// The offline diagnostic passes the provenance of the snapshot it read out of
	// the trace instead, and it has to. "Checked against this page" is a claim
	// about the browser's state right now; a rendering produced from a file
	// cannot make that claim, and the one reader who needs to be able to tell
	// the two apart is a human deciding whether to trust the card (ADR-0026).
	PageNote string
}

// resolved is one entry as it will be shown: the fresh ref from the page in
// hand, or ok=false when the entry's predicate no longer matches — in which
// case it is dropped from the injection and counted as staleness instead.
type resolved struct {
	ok  bool
	ref string
}

// RenderCard produces the text injected after a call result, or "" when there
// is nothing worth saying.
func RenderCard(card *SiteCard, opts RenderOptions) string {
	if card == nil {
		return ""
	}
	if opts.MaxTokens <= 0 {
		opts.MaxTokens = DefaultInjectTokens
	}

	// The compressed view is a cache of a render, so it is only a substitute for
	// the card while it still describes the card. A revision written after the
	// last compression makes it stale, and serving it would hide whatever the
	// newest evidence said — which is how a newly learned failure can go missing
	// from every subsequent injection without a single error anywhere.
	//
	// It is a substitute for a *render*, though, and two of the things a render
	// can be asked for are not in it at all:
	//
	//   - Live refs. The compressed view is the model's prose (ADR-0022), so it
	//     contains no @eN and the Resolver has nothing to bind. A snapshot is the
	//     only injection point that can hand back a usable ref — that is the
	//     whole reason it exists (ADR-0019) — so short-circuiting before the
	//     Resolver was consulted made the site-map tier stop working on exactly
	//     the calls that need it, silently, and only for hosts with a key
	//     configured.
	//   - The map alone. OnlyMap is the second injection point's shape, and the
	//     compressed view is the opposite of that shape.
	//
	// So the cache is used only where it is a like-for-like substitute: a
	// landing render, with nothing to resolve against.
	//
	// `stale` is false here on purpose and not an oversight: a landing has no
	// page behind it, so there is nothing to check the card against. Every
	// snapshot — the one call that does have a page — now takes the path below.
	if opts.Compressed && !opts.OnlyMap && opts.Resolver == nil &&
		card.Compressed != "" && card.CompressedRev == card.Revision {
		if out := finish(opts, card.Host, card.Compressed, false); out != "" {
			return out
		}
	}

	stale := 0
	var lines []string
	if opts.Offline && len(card.Knowledge) > 0 {
		lines = append(lines, "Read strategies (offline, check on the live page):")
		for _, k := range card.Knowledge {
			if safeRead(k.Strategy) && validPurpose(k.Purpose) {
				lines = append(lines, fmt.Sprintf("  - [%s] %s (%s %s)", k.Status, k.Purpose, k.Strategy.Command, k.Strategy.Params.Selector))
			}
		}
	}

	// Tier 1: the site map. Resolve every predicate against the live page so
	// the agent gets a ref from *this* snapshot, never a stored one. The header
	// is only emitted if an entry survived: a section that says "here is what I
	// know" and then lists nothing is worse than saying nothing, because it
	// reads as though something was withheld.
	//
	// The site map is only rendered when there is a live page to resolve it
	// against. Without one the only thing available to print is the predicate
	// and, at worse, a ref remembered from some earlier snapshot — and a ref the
	// agent cannot act on is worse than no ref at all, because it looks
	// actionable. (An earlier version printed stored refs here; the end-to-end
	// test caught it resolving a landing against the *previous* visit's digest.)
	//
	// So the two injection points carry different halves: the landing carries
	// what is true regardless of the page — the failures and the working
	// sequences — and the first snapshot carries the map, because that is the
	// call where a ref belonging to *this* page can be produced for free.
	if opts.Resolver != nil {
		var mapLines []string
		for _, e := range card.Map {
			if opts.BrowserID != "" && e.Browser != "" && e.Browser != opts.BrowserID {
				continue // observed under a different browser profile (ADR-0019)
			}
			p := resolveEntry(e.Pred, opts.Resolver)
			if !p.ok {
				stale++
				continue
			}
			// The name comes along because a map with several "text container →
			// @eN" lines and no labels is a list the agent cannot act on: it does
			// not know which ref is which. The budget guard below still trims the
			// whole section if the card is enormous.
			label := e.Pred.String()
			if e.Pred.Name == "" {
				label = e.Pred.Role
			}
			mapLines = append(mapLines, fmt.Sprintf("  - %s · %s → %s%s", e.Purpose, label, p.ref, seenNote(e)))
		}
		if len(mapLines) > 0 {
			lines = append(lines, "Site map ("+mapNote(opts)+"):")
			lines = append(lines, mapLines...)
		}
	}

	// Tier 2: failures. Cheap, and the most reliable thing on the card.
	var failLines []string
	if !opts.OnlyMap {
		for _, f := range card.Failures {
			failLines = append(failLines, "  - "+failureLine(f))
		}
	}
	if len(failLines) > 0 {
		lines = append(lines, "Observed to fail here (do not repeat):")
		lines = append(lines, failLines...)
	}

	// Tier 3: procedures, and only the corroborated ones. A candidate seen once
	// is on the card (that is how the count survives a restart) but stays
	// hidden: it is the one tier whose evidence is a "no error", and a single
	// no-error is exactly the false positive ADR-0003's 420K get_html would
	// have produced. Trimmed first, so it is built last and dropped first.
	procIdx := -1
	var shown []ProcedureEntry
	if !opts.OnlyMap {
		for _, p := range card.Procedures {
			if p.Successes >= ProcedureCorroboration {
				shown = append(shown, p)
			}
		}
	}
	if len(shown) > 0 {
		procIdx = len(lines)
		lines = append(lines, "Sequences that worked here:")
		for _, p := range shown {
			lines = append(lines, "  - "+procedureLine(p))
		}
	}

	// Trim until it fits, dropping the weakest tier first.
	for {
		body := joinLines(lines)
		if estimateTokens(body) <= opts.MaxTokens {
			break
		}
		if procIdx >= 0 && procIdx < len(lines) {
			lines = lines[:procIdx]
			procIdx = -1
			continue
		}
		// Nothing left to drop by tier: shed individual lines from the end of
		// the list until it fits. A truncated card is still useful; an
		// oversized one costs the context it was meant to save.
		if len(lines) <= 1 {
			break
		}
		lines = lines[:len(lines)-1]
	}

	if len(lines) == 0 {
		// Everything the card claimed is gone. Saying so is more useful than
		// saying nothing: the agent should fall back to a fresh snapshot.
		if stale > 0 {
			return finish(opts, card.Host, "This card no longer matches the page; take a fresh snapshot and do not trust these notes.", true)
		}
		return ""
	}
	return finish(opts, card.Host, joinLines(lines), stale > 0)
}

func finish(opts RenderOptions, host, body string, stale bool) string {
	header := fmt.Sprintf("[%s] %s\n", InjectionLabel, host)
	notice := ""
	if stale {
		// The tense matters for the same reason the map header's does: a card
		// rendered offline is reporting that its entries did not match *that*
		// page, not that they stopped matching *this* one. The advice is the
		// same either way, so only the claim needs rewording.
		if opts.PageNote != "" {
			notice = "\n  (some notes above did not match that page — take a fresh snapshot to re-check)"
		} else {
			notice = "\n  (some notes above no longer match this page — re-check with a snapshot)"
		}
	}
	out := header + body + notice
	if len(out) == 0 || estimateTokens(out) <= opts.MaxTokens+16 {
		return out
	}
	// Only the *body* is cut, never the assembled string.
	//
	// The budget loop above trims the body to MaxTokens and then this adds the
	// header and the notice (~18 tokens) on top, so a body that legitimately
	// landed at the budget overflowed the slack — and truncateLines cuts from
	// the end, where the notice is. The result was a card that ended in "…"
	// with a fully-resolved-looking site map and *no* staleness warning: the
	// caveat removed, the claims it was warning about kept. That is the more
	// dangerous direction of the two, and it is the exact silent truncation the
	// whole stale plumbing exists to prevent.
	//
	// The notice is load-bearing, so it is a fixed cost, spent before the body
	// is measured — including the ellipsis the cut itself appends.
	budget := opts.MaxTokens + 16 - estimateTokens(header) - estimateTokens(notice) - estimateTokens("\n…")
	if budget < 0 {
		budget = 0
	}
	return header + truncateLines(body, budget) + notice
}

// mapNote is what the site map section claims it was checked against. It is the
// one line in a card that makes a claim about the world outside the card, so it
// is the one line that has to name its evidence rather than assume it.
func mapNote(opts RenderOptions) string {
	if opts.PageNote == "" {
		return "checked against this page"
	}
	return "resolved against " + opts.PageNote
}

func joinLines(lines []string) string {
	return strings.Join(lines, "\n")
}

func resolveEntry(pred Predicate, resolver func(Predicate) (string, bool)) resolved {
	if resolver == nil {
		return resolved{ok: false}
	}
	ref, ok := resolver(pred)
	if !ok {
		return resolved{ok: false}
	}
	return resolved{ok: true, ref: "@" + strings.TrimPrefix(ref, "@")}
}

// seenNote reports how often a call succeeded on this control. The predicate is
// deliberately not repeated here: when there is no page to resolve against, the
// line already shows the predicate as its target.
func seenNote(e MapEntry) string {
	if e.Uses > 1 {
		return fmt.Sprintf(" (%dx)", e.Uses)
	}
	return ""
}

func failureLine(f FailureEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s on %s", f.Signature, orAny(f.Command, "this page"))
	if f.Sel != "" {
		fmt.Fprintf(&b, " with %q", f.Sel)
	}
	if f.Count > 1 {
		fmt.Fprintf(&b, " (%dx)", f.Count)
	}
	return b.String()
}

// procedureLine renders the command sequence only.
//
// Two things are deliberately dropped. The Goal is derived from the same
// sequence (`goalOf` is a function of it), so prefixing it would state the
// sequence twice. And a step's recorded ref is dropped because it is a ref from
// *some earlier snapshot*: it addresses nothing on the page the agent is looking
// at now. The site map is where a usable handle comes from, and it is resolved
// against the live page above. A procedure says what order worked; the map says
// where the things are.
func procedureLine(p ProcedureEntry) string {
	parts := make([]string, 0, len(p.Steps))
	for _, s := range p.Steps {
		parts = append(parts, s.Command)
	}
	return strings.Join(parts, " → ")
}

func orAny(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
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

func truncateLines(s string, maxTokens int) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 1 && estimateTokens(strings.Join(lines, "\n")) > maxTokens {
		lines = lines[:len(lines)-1]
	}
	out := strings.Join(lines, "\n")
	if len(lines) == 1 {
		// One line and still over budget: shedding lines cannot help, and the
		// loop above refuses to drop the last one. That is not a corner case —
		// the ADR-0022 compressed view is a single block by construction
		// (sanitizeCompressed folds the model's reply onto one line), and
		// refreshCompressed stores up to maxCompressedRunes of it, so a long
		// reply rendered at roughly 500 estimated tokens against a 400-token
		// budget on every landing and every snapshot. Trimming the rune count
		// is what the budget is actually about.
		out = truncateRunes(out, maxTokens)
	}
	return out + "\n…"
}

// truncateRunes cuts a string down to an estimated token budget, by runes.
//
// The estimate is characters over the usual ratio, so shrinking the rune count
// shrinks the estimate; the loop converges in a few passes and the exactness
// does not matter, because the caller only needs to land near the budget.
func truncateRunes(s string, maxTokens int) string {
	if maxTokens <= 0 {
		return ""
	}
	r := []rune(s)
	for len(r) > 1 && estimateTokens(string(r)) > maxTokens {
		// Cut proportionally to how far over the budget it is, with a floor so
		// it always makes progress.
		over := estimateTokens(string(r)) - maxTokens
		cut := len(r) * over / max(1, estimateTokens(string(r)))
		if cut < 1 {
			cut = 1
		}
		r = r[:len(r)-cut]
	}
	return string(r)
}

// RenderStaleNotice is the short form used by the verification pass: the card
// was already shown at the landing, and this says only that it no longer fits
// the page. A note that stayed silent while it still matched is what makes
// speaking up here worth the tokens.
func RenderStaleNotice(host string) string {
	return fmt.Sprintf("[%s] %s\nThese notes no longer match this page — take a fresh snapshot and treat the earlier ones as out of date.",
		InjectionLabel, host)
}

// VerifyCard reports how many of a card's entries still match the page, and the
// fresh refs for the ones that do. The injection path uses the refs; the
// learner uses the count to decide a card is stale enough to rebuild.
func VerifyCard(card *SiteCard, digest *PageDigest, browserID string) (refs map[string]string, missing int) {
	refs = make(map[string]string)
	if card == nil {
		return refs, 0
	}
	if digest == nil {
		return refs, len(card.Map)
	}
	for _, e := range card.Map {
		if browserID != "" && e.Browser != "" && e.Browser != browserID {
			continue
		}
		ref, ok := digest.Resolve(e.Pred)
		if !ok {
			missing++
			continue
		}
		refs[e.Pred.String()] = "@" + strings.TrimPrefix(ref, "@")
	}
	return refs, missing
}

// LastDigestFor returns the most recent page digest recorded for host among
// recs, and when it was seen. The digest rides on the trace record, so both
// callers reach it without a second store: the CLI reads its own handle of the
// stream (which works with the service stopped), and the control plane reads
// the handle it already holds (ADR-0039's memory_show).
//
// The records come from the caller rather than being read here, because *which*
// handle is opened is the caller's decision and not this function's: opening a
// second one over the live file is what ADR-0036 warns about, and the answer
// differs between a running daemon and a stopped one.
func LastDigestFor(recs []TraceRecord, host string) (*PageDigest, int64) {
	var (
		best  *PageDigest
		bestA int64
	)
	for _, r := range recs {
		if r.Page == nil || r.Host != host {
			continue
		}
		// >= so a later record wins ties, which is what "most recent" means when
		// two snapshots land in the same millisecond.
		if best == nil || r.AtMs >= bestA {
			best, bestA = r.Page, r.AtMs
		}
	}
	return best, bestA
}

// LastPageDigest reports the newest page the control plane recorded for a host,
// read through the Manager's own stream handle.
//
// The scan is incremental. ReadFrom takes a starting line index, so this keeps
// a cursor and reads only what has been appended since the last call, folding
// each new record into a per-host "newest so far" map.
//
// It was a whole-file ReadFrom(0) first, and then a memo keyed on a stream
// stamp — which was worse than useless, because the stream grows on every
// command the router sends, and ADR-0039 puts this on a path the skills mandate
// on every landing. The stamp therefore moved between essentially every pull,
// so the memo never hit and every call re-decoded the file (and its retained
// generation) from byte 0: hundreds of milliseconds and a large transient
// allocation, bought with a mutex and a clone. A cursor has no invalidation
// question at all, which is the property the stamp version was reaching for.
func (m *Manager) LastPageDigest(host string) (*PageDigest, int64, error) {
	if m == nil || m.stream == nil {
		return nil, 0, nil
	}

	// Held across the read, deliberately. The alternative — read outside the
	// lock, merge inside — needs a second copy of the scan position and gets
	// the two racers advancing it out of order. The read is a tail now, so
	// serialising it costs one record per concurrent pull.
	// Trace appends are queued off the command path; make them visible to the
	// scan before reading so a pull sees the snapshot that just landed.
	m.flushTrace()
	m.pageMu.Lock()
	defer m.pageMu.Unlock()

	if m.pageBest == nil {
		m.pageBest = map[string]pageDigestAnswer{}
	}
	if rot := m.stream.Stamp(); rot.RotatedSize != m.pageRot.RotatedSize || rot.RotatedModNs != m.pageRot.RotatedModNs {
		// A rotation renumbered every index below. Rescan from zero — cheap,
		// because it is a rotation and the retained generation is one file —
		// and keep the accumulated best, which folding is idempotent against.
		m.pageScanLine = 0
		m.pageRot = rot
	} else if m.pageScanLine == 0 && rot.ActiveSize > 0 {
		// First scan after start-up, when there is no rotation to detect.
		m.pageRot = rot
	}
	recs, next, _, err := m.stream.ReadFrom(m.pageScanLine)
	if err != nil {
		// The cursor is not advanced on a failure, so the next call re-reads the
		// same span rather than skipping past records it never saw.
		return nil, 0, err
	}
	m.pageScanLine = next
	for _, r := range recs {
		if r.Page == nil {
			continue
		}
		cur, ok := m.pageBest[r.Host]
		// >= so a later record wins a same-millisecond tie, matching
		// LastDigestFor: two answers for "most recent" is one bug too many.
		if ok && r.AtMs < cur.atMs {
			continue
		}
		m.pageBest[r.Host] = pageDigestAnswer{digest: cloneDigest(r.Page), atMs: r.AtMs}
	}

	hit := m.pageBest[host]
	// A copy on the way out, because this map is shared state that outlives the
	// call and a cache is exactly the thing a future caller will treat as
	// read-only. Sorting Nodes on it would corrupt every other pull in flight.
	// Same reasoning as Store.read handing out cloneCard(cached).
	return cloneDigest(hit.digest), hit.atMs, nil
}

// cloneDigest deep-copies a page digest. The Nodes slice is the mutable part;
// the rest is scalars.
func cloneDigest(d *PageDigest) *PageDigest {
	if d == nil {
		return nil
	}
	out := *d
	out.Nodes = append([]NodeSig(nil), d.Nodes...)
	for i := range out.Nodes {
		if attrs := d.Nodes[i].Attrs; attrs != nil {
			m := make(map[string]string, len(attrs))
			for k, v := range attrs {
				m[k] = v
			}
			out.Nodes[i].Attrs = m
		}
	}
	return &out
}

// OfflineRender is one resolved-against-a-recorded-page rendering, plus what a
// reader needs in order not to over-read it: how many map entries matched, and
// how many did not.
type OfflineRender struct {
	Text     string
	Matched  int
	Total    int
	Missing  int
	SeenAtMs int64
	PageURL  string
}

// RenderResolvedOffline renders a card with its site map resolved against a
// recorded page and returns the counts alongside it.
//
// This is the half `bridge memory show --resolve` and the MCP `memory_show`
// were each implementing separately: the same header lines, the same
// provenance sentence, the same RenderOptions. ADR-0026's requirement — that the
// provenance be stated where the reader is already looking — is the kind of
// thing that has to be changed in both places at once, which is exactly what a
// copy does not do.
//
// The counts describe the *card*, not the body below them, and the caller is
// expected to say so. RenderCard trims to MaxTokens by shedding lines from the
// end with no marker, so a header that reported only what survived would be
// wrong in the other direction; the honest claim is about the card, with the
// cap stated alongside it.
func RenderResolvedOffline(card *SiteCard, digest *PageDigest, atMs int64) OfflineRender {
	if card == nil {
		return OfflineRender{}
	}
	if digest == nil {
		return OfflineRender{
			Text:    RenderCard(card, RenderOptions{Offline: true, MaxTokens: DefaultInjectTokens}),
			Total:   len(card.Map),
			Missing: len(card.Map),
		}
	}

	_, missing := VerifyCard(card, digest, "")
	out := OfflineRender{
		Total:    len(card.Map),
		Missing:  missing,
		Matched:  len(card.Map) - missing,
		SeenAtMs: atMs,
		PageURL:  digest.URL,
		Text: RenderCard(card, RenderOptions{Offline: true,
			MaxTokens: DefaultInjectTokens,
			Resolver:  func(p Predicate) (string, bool) { return digest.Resolve(p) },
			// Deliberately never the empty default: that string means "the page
			// in hand", which is true of the injection and false of anything read
			// out of a file.
			PageNote: "the page seen " + FormatMs(atMs),
		}),
	}
	return out
}

// FormatMs renders a millisecond timestamp for a provenance line. Local time
// because every reader of these lines is a person or an agent looking at the
// same machine the control plane runs on, and the answer to "how long ago was
// that" is a wall-clock reading.
//
// Exported because the MCP memory tools print timestamps beside this one — a
// card's revision time and the page its map resolved against — and two
// formatters that were meant to agree is the same duplication that
// RenderResolvedOffline was extracted to end.
func FormatMs(ms int64) string {
	if ms == 0 {
		return "-"
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}
