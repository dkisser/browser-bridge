// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"browser-bridge/internal/core"
)

const leaseDuration = 15 * time.Minute
const maxStrategies = 64

type pageScope struct {
	host, page, document, view, landmarks string
	tab                                   int
}
type readEvidence struct {
	scope                   pageScope
	strategy                ReadStrategy
	strategyIssue           string
	knowledge               string
	version                 int
	ok, eligible, attempted bool
	eligibility, reason     string
	status                  KnowledgeStatus
	result                  *feedbackResult
	expires                 int64
}
type livePage struct {
	scope         pageScope
	expires       int64
	size          int
	failed, shown bool
	prompted      map[ReadStrategy]bool
}
type liveKnowledge struct {
	mu                  sync.Mutex
	operations, recalls map[string]*readEvidence
	pages               map[int]*livePage
}

// Leases are local to one service/browser. No raw page, response, or URL
// survives the call. An expired ID can never cause a default browser read.
func (l *liveKnowledge) begin() {
	l.mu.Lock()
	if l.pages == nil {
		l.pages = make(map[int]*livePage)
		l.operations = make(map[string]*readEvidence)
		l.recalls = make(map[string]*readEvidence)
	}
	now := nowMs()
	for _, pool := range []map[string]*readEvidence{l.operations, l.recalls} {
		for id, item := range pool {
			if item.expires <= now {
				delete(pool, id)
			}
		}
	}
	for id, p := range l.pages {
		if p.expires <= now {
			delete(l.pages, id)
		}
	}
}
func issue(pool map[string]*readEvidence, prefix string, e readEvidence) string {
	if len(pool) >= 2048 {
		var oldest string
		for id, item := range pool {
			if oldest == "" || item.expires < pool[oldest].expires {
				oldest = id
			}
		}
		delete(pool, oldest)
	}
	id := prefix + core.NewID()
	e.expires = nowMs() + leaseDuration.Milliseconds()
	pool[id] = &e
	return id
}

func fingerprint(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func scopeOf(tab int, o core.Observation) pageScope {
	u, err := url.Parse(o.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || o.Document == "" || o.View == "" || tab <= 0 {
		return pageScope{}
	}
	// Match conservatively across visits, including hash routes. Never persist
	// the URL or use the host alone to authorize a scoped read.
	return pageScope{Host(o.URL), fingerprint(o.URL), o.Document, o.View, o.Landmarks, tab}
}

// ariaRoles is the vocabulary a role attribute value may take: every concrete
// (non-abstract) role of WAI-ARIA 1.2, plus the two roles mark and suggestion
// that WAI-ARIA 1.3 has in draft.
//
// The vocabulary is closed either way, so [role="row"] describes page
// structure and can never carry a thread ID, account or message value. mark
// and suggestion are kept rather than dropped: they are 1.3 drafts, but a role
// token is still a fixed enum, so keeping them widens what can be learned
// without widening what can leak (ADR-0064).
var ariaRoles = map[string]bool{
	"alert": true, "alertdialog": true, "application": true, "article": true,
	"banner": true, "blockquote": true, "button": true, "caption": true,
	"cell": true, "checkbox": true, "code": true, "columnheader": true,
	"combobox": true, "complementary": true, "contentinfo": true,
	"definition": true, "deletion": true, "dialog": true, "directory": true,
	"document": true, "emphasis": true, "feed": true, "figure": true,
	"form": true, "generic": true, "grid": true, "gridcell": true,
	"group": true, "heading": true, "img": true, "insertion": true,
	"link": true, "list": true, "listbox": true, "listitem": true, "log": true,
	"main": true, "mark": true, "marquee": true, "math": true,
	"menu": true, "menubar": true, "menuitem": true, "menuitemcheckbox": true,
	"menuitemradio": true, "meter": true, "navigation": true, "none": true,
	"note": true, "option": true, "paragraph": true, "presentation": true,
	"progressbar": true, "radio": true, "radiogroup": true, "region": true,
	"row": true, "rowgroup": true, "rowheader": true, "scrollbar": true,
	"search": true, "searchbox": true, "separator": true, "slider": true,
	"spinbutton": true, "status": true, "strong": true, "subscript": true,
	"suggestion": true, "superscript": true, "switch": true, "tab": true,
	"table": true, "tablist": true, "tabpanel": true, "term": true,
	"textbox": true, "time": true, "timer": true, "toolbar": true,
	"tooltip": true, "tree": true, "treegrid": true, "treeitem": true,
}

func isLowerAlpha(c byte) bool { return c >= 'a' && c <= 'z' }
func isAlpha(c byte) bool      { return isLowerAlpha(c) || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }

// validAttrNameFold reports whether an attribute name has a shape a browser
// accepts. The name is compared case-insensitively: HTML lower-cases
// attribute names, so [ROLE="row"] and [role="row"] are the same attribute.
func validAttrNameFold(name string) bool {
	if len(name) < 1 || len(name) > 40 {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isAlpha(name[i]) && name[i] != '-' {
			return false
		}
	}
	return true
}

// htmlTags is the set of HTML element names a leading word may be.
//
// A leading word that is not one of them is a text selector, not a tag: the
// extension resolves a bare word as "the element whose text is this", which
// is page text, not structure. A custom element name always contains a
// hyphen ("my-widget"), so a hyphenated word is read as a tag even when the
// list does not know it (ADR-0064).
var htmlTags = map[string]bool{
	"a": true, "abbr": true, "address": true, "area": true, "article": true,
	"aside": true, "audio": true, "b": true, "base": true, "bdi": true,
	"bdo": true, "blockquote": true, "body": true, "br": true, "button": true,
	"canvas": true, "caption": true, "center": true, "cite": true, "code": true,
	"col": true, "colgroup": true, "data": true, "datalist": true, "dd": true,
	"del": true, "details": true, "dfn": true, "dialog": true, "dir": true,
	"div": true, "dl": true, "dt": true, "em": true, "embed": true,
	"fieldset": true, "figcaption": true, "figure": true, "font": true,
	"footer": true, "form": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "head": true, "header": true,
	"hgroup": true, "hr": true, "html": true, "i": true, "iframe": true,
	"img": true, "input": true, "ins": true, "kbd": true, "label": true,
	"legend": true, "li": true, "link": true, "main": true, "map": true,
	"mark": true, "menu": true, "meta": true, "meter": true, "nav": true,
	"noframes": true, "noscript": true, "object": true, "ol": true,
	"optgroup": true, "option": true, "output": true, "p": true,
	"param": true, "picture": true, "pre": true, "progress": true, "q": true,
	"rp": true, "rt": true, "ruby": true, "s": true, "samp": true,
	"script": true, "search": true, "section": true, "select": true,
	"slot": true, "small": true, "source": true, "span": true,
	"strike": true, "strong": true, "sub": true, "summary": true, "sup": true,
	"table": true, "tbody": true, "td": true, "template": true,
	"textarea": true, "tfoot": true, "th": true, "thead": true, "time": true,
	"title": true, "tr": true, "track": true, "tt": true, "u": true,
	"ul": true, "var": true, "video": true, "wbr": true,
}

// isTagWord reports whether a leading word names an element rather than
// naming a piece of page text.
func isTagWord(word string) bool {
	if word == "" {
		return false
	}
	if htmlTags[word] {
		return true
	}
	return strings.Contains(word, "-")
}

// structuralAttr checks one attribute selector.
//
// Only a role equality test against the closed ARIA vocabulary is admitted.
// Everything else is either a shape the grammar does not accept
// (non_structural_selector) or a shape that can carry a page value
// (attribute_value).
func structuralAttr(inner string) string {
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return "non_structural_selector"
	}
	eq := strings.IndexByte(inner, '=')
	if eq < 0 {
		// A presence test: [id], [name], [value], [href], [data-x].
		// ADR-0063 refused #some-id because ids identify a single account,
		// thread or record; a presence test on those attributes matches the
		// same objects, and a recall takes the first match. The allow list
		// only ever held role equality, so presence is not admitted
		// (ADR-0064).
		return "non_structural_selector"
	}
	name := strings.TrimSpace(inner[:eq])
	if !validAttrNameFold(name) {
		return "non_structural_selector"
	}
	// Anything but equality (~=, ^=, $=, *=, |=, !=) asks a different
	// question than "is this a role", so it is a shape, not a page value.
	if strings.ContainsRune("~^$*|!=", rune(name[len(name)-1])) {
		return "non_structural_selector"
	}
	if !strings.EqualFold(name, "role") {
		return "attribute_value"
	}
	val := strings.TrimSpace(inner[eq+1:])
	if strings.HasPrefix(val, "=") {
		// A doubled operator is malformed, not a page value.
		return "non_structural_selector"
	}
	if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
		val = strings.TrimSpace(val[1 : len(val)-1])
	} else if strings.ContainsAny(val, `"'`) {
		return "attribute_value"
	}
	// Role values are matched case-insensitively, the way HTML-AAM reads
	// them: [role="ROW"] is the same role as [role="row"].
	if !ariaRoles[strings.ToLower(val)] {
		return "attribute_value"
	}
	return ""
}

// structuralSelector admits compound structural CSS only: an optional tag
// followed by classes and standard ARIA role equality tests. It returns "" when
// admitted or a stable, page-free reason code (ADR-0063, ADR-0064).
func structuralSelector(sel string) string {
	if sel == "" {
		return "selector_required"
	}
	if len(sel) > 128 {
		return "selector_too_long"
	}
	if strings.HasPrefix(sel, "@") {
		return "ref_selector"
	}
	i := 0
	tag := ""
	if isLowerAlpha(sel[0]) {
		for i < len(sel) && (isLowerAlpha(sel[i]) || isDigit(sel[i]) || sel[i] == '-') {
			i++
		}
		tag = sel[:i]
	}
	parts := 0
	for i < len(sel) {
		switch sel[i] {
		case '.':
			i++
			start := i
			for i < len(sel) && (isAlpha(sel[i]) || sel[i] == '_' || sel[i] == '-') {
				i++
			}
			if i-start < 1 || i-start > 40 {
				return "non_structural_selector"
			}
			parts++
		case '[':
			end := strings.IndexByte(sel[i:], ']')
			if end < 0 {
				return "non_structural_selector"
			}
			if reason := structuralAttr(sel[i+1 : i+end]); reason != "" {
				return reason
			}
			i += end + 1
			parts++
		case ':':
			if !strings.HasPrefix(sel[i:], ":has([") {
				return "non_structural_selector"
			}
			end := strings.IndexByte(sel[i:], ']')
			if end < 0 || i+end+1 >= len(sel) || sel[i+end+1] != ')' {
				return "non_structural_selector"
			}
			if reason := structuralAttr(sel[i+6 : i+end]); reason != "" {
				return reason
			}
			i += end + 2
			parts++
		case '#':
			return "id_selector"
		default:
			return "non_structural_selector"
		}
	}
	if parts == 0 {
		// A word that names no element is a text selector, and a text
		// selector carries page text (ADR-0064). Only a real element name
		// is a bare tag.
		if !isTagWord(tag) {
			return "non_structural_selector"
		}
		return "bare_tag"
	}
	return ""
}

const maxPurposeRunes = 64

var (
	longDigitRun = regexp.MustCompile(`\p{N}{6,}`)
	// A scheme-less host name: label, dot, alphabetic top level domain.
	// ADR-0063 blocks URLs; a host without its scheme is the same leak.
	hostName = regexp.MustCompile(`^(?i:[a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)
	ipv4Addr = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){3}$`)
	// Ordinary sentence punctuation in English and Chinese. Deliberately
	// excludes @ (accounts), # (IDs / CSS IDs), = < > [ ] ` \ { } | (markup,
	// selectors, templates) and control characters such as newlines.
	purposePunctuation = map[rune]bool{
		'_': true, '-': true, '.': true, ',': true, '\'': true, '’': true,
		'"': true, '“': true, '”': true, '‘': true, '?': true, '!': true,
		':': true, ';': true, '(': true, ')': true, '/': true, '·': true,
		'，': true, '。': true, '、': true, '：': true, '；': true,
		'？': true, '！': true, '（': true, '）': true,
	}
)

// normalizePurpose trims a purpose and puts it in NFC, so that the same text
// typed with and without combining marks is judged the same way and stored in
// one shape (ADR-0064).
func normalizePurpose(purpose string) string {
	return norm.NFC.String(strings.TrimSpace(purpose))
}

// isCJK reports whether a rune is a CJK ideograph, kana or Hangul syllable.
// Chinese and Japanese sentences carry counts inside a word ("第3个"), so the
// identifier rules treat a mostly-CJK word as prose rather than as an id.
func isCJK(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF, r >= 0x3400 && r <= 0x4DBF,
		r >= 0xF900 && r <= 0xFAFF, r >= 0x3040 && r <= 0x30FF,
		r >= 0xAC00 && r <= 0xD7AF:
		return true
	}
	return false
}

// isHexWord reports whether every character of a word is a hex digit.
func isHexWord(tok string) bool {
	if tok == "" {
		return false
	}
	for _, r := range tok {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// hasLongDigitGroup reports whether a word is made of digit groups joined by
// separators and one of those groups carries five digits or more.
//
// "2026-12-21" is a date and every group is short; "12345-67890" is a
// record id. The separators stay inside the word: cutting at them would hide
// the id behind two harmless-looking halves. Only the digits are counted, so
// a clock time ("15:30") is not a long group.
func hasLongDigitGroup(tok string) bool {
	groups := strings.FieldsFunc(tok, func(r rune) bool {
		return r == '-' || r == '_' || r == '/' || r == '.'
	})
	for _, g := range groups {
		digits := 0
		for _, r := range g {
			if unicode.IsNumber(r) {
				digits++
			}
		}
		if digits >= 5 {
			return true
		}
	}
	return false
}

// identifierLike reports whether a word looks like an identifier rather than
// a word of a sentence.
//
// The rules are deliberately narrow, because the two errors cost different
// things: a false rejection loses a learnable read, while a false
// acceptance stores a page value in a card that outlives the visit
// (ADR-0064).
func identifierLike(tok string) bool {
	digits, letters, cjk := 0, 0, 0
	for _, r := range tok {
		switch {
		case unicode.IsNumber(r):
			digits++
		case unicode.IsLetter(r):
			letters++
			if isCJK(r) {
				cjk++
			}
		}
	}
	// A long run of digits is an account or record number wherever it sits,
	// including inside a Chinese sentence.
	if longDigitRun.MatchString(tok) {
		return true
	}
	// Digits alone, in groups: an id unless every group is short enough to
	// be a date.
	if letters == 0 && digits > 0 && hasLongDigitGroup(tok) {
		return true
	}
	// Letters and digits together: an id when the digits are dense enough.
	// One stray digit in a word ("OAuth2", "第3个") is a version or a count.
	// A word that is mostly Chinese prose is exempt for the same reason.
	if letters > 0 && digits >= 3 && cjk < 3 {
		return true
	}
	// A long hex word is a digest or a hash, never a purpose.
	if isHexWord(tok) && len(tok) >= 7 && (digits > 0 || len(tok) >= 8) {
		return true
	}
	return false
}

// hostLike reports whether a word names a host: "example.com",
// "www.example.com/mail" or a bare IPv4 address.
func hostLike(tok string) bool {
	host := tok
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	host = strings.TrimRight(host, ".,;:!?'\"、。，；：！？")
	if host == "" {
		return false
	}
	return ipv4Addr.MatchString(host) || hostName.MatchString(host)
}

// purposeIssue checks a candidate purpose without retaining it (ADR-0063,
// ADR-0064). Mechanical rules stop identifiers, accounts, URLs and markup;
// distinguishing a generic goal from a pure-letter name or page instruction
// remains the submitting agent's responsibility.
func purposeIssue(purpose string) string {
	p := normalizePurpose(purpose)
	if p == "" {
		return "missing"
	}
	if utf8.RuneCountInString(p) > maxPurposeRunes {
		return "too_long"
	}
	if strings.Contains(p, "://") {
		return "disallowed_characters"
	}
	letters := 0
	for _, r := range p {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsNumber(r), r == ' ', purposePunctuation[r]:
		default:
			return "disallowed_characters"
		}
	}
	if letters == 0 {
		return "no_letters"
	}
	// Words are split on whitespace only. Cutting a word at its connectors
	// would turn "18f2-a9c" into two harmless halves.
	for _, tok := range strings.Fields(p) {
		if hostLike(tok) {
			return "disallowed_characters"
		}
		if identifierLike(tok) {
			return "identifier_like"
		}
	}
	return ""
}

func validPurpose(purpose string) bool { return purposeIssue(purpose) == "" }

// admitStrategy is the one admission check (ADR-0064).
//
// It answers a single question: may this strategy become a reusable
// knowledge entry? It returns "" when it may, otherwise the reason code.
// Every path that admits a strategy — candidate creation, recommendation,
// recall and offline rendering — goes through it, so the four cannot drift
// apart the way a second copy of the rules did (ADR-0063).
func admitStrategy(s ReadStrategy) string {
	if !core.IsReadCommand(s.Command) {
		return "unsupported_command"
	}
	p := s.Params
	if p.Filter != "" && p.Filter != "interactive" && p.Filter != "full" {
		return "unsupported_filter"
	}
	if p.MaxChars < 0 || p.MaxChars > 100000 {
		return "unsupported_max_chars"
	}
	if p.Selector == "" {
		if s.Command == "snapshot" {
			return "whole_page"
		}
		return "selector_required"
	}
	return structuralSelector(p.Selector)
}

func safeRead(s ReadStrategy) bool { return admitStrategy(s) == "" }

// asInt reads the integer shapes a JSON number arrives in.
func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n != math.Trunc(n) {
			return 0, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	}
	return 0, false
}

// readStrategy reads the fields a reusable strategy is made of.
//
// Every field is read on its own: a field of the wrong type is reported as
// its own reason and the remaining fields are still read. Reading the whole
// parameter object at once used to turn one bad field into an empty
// strategy, and an empty strategy was then reported as an unsupported
// command, which is not why the read failed (ADR-0064).
func readStrategy(cmd core.CommandPayload) (ReadStrategy, string) {
	p := ReadParams{}
	issue := ""
	if v, ok := cmd.Params["selector"]; ok && v != nil {
		if s, isString := v.(string); isString {
			p.Selector = s
		} else {
			issue = "unsupported_selector"
		}
	}
	if v, ok := cmd.Params["filter"]; ok && v != nil {
		if s, isString := v.(string); isString {
			p.Filter = s
		} else if issue == "" {
			issue = "unsupported_filter"
		}
	}
	if v, ok := cmd.Params["max_chars"]; ok && v != nil {
		if n, isInt := asInt(v); isInt {
			p.MaxChars = n
		} else if issue == "" {
			issue = "unsupported_max_chars"
		}
	}
	return ReadStrategy{cmd.Command, p}, issue
}

// classifyRead is the single eligibility decision shared by FinishRead and
// MemoryRequest (ADR-0062): whatever a read reports here is exactly what
// feedback validation enforces.
func classifyRead(cmd core.CommandPayload, obs core.Observation, e readEvidence) (string, string) {
	if id, _ := cmd.Params["recallId"].(string); id != "" {
		if e.knowledge != "" {
			return core.EligibilityRecallOnly, "recall"
		}
		return core.EligibilityNone, "unknown_recall"
	}
	if !e.ok {
		return core.EligibilityNone, "read_failed"
	}
	if e.scope.host == "" || e.scope.document == "" || e.scope.view == "" {
		return core.EligibilityNone, "unsupported_scope"
	}
	if cmd.Params["expected"] != nil {
		return core.EligibilityNone, "expected_guard"
	}
	if e.strategyIssue != "" {
		return core.EligibilityNone, e.strategyIssue
	}
	// The admission rules come before the match check on purpose. The
	// extension reports matched=false for a ref selector, because a ref is
	// not CSS and cannot be compared with querySelector, so a match check
	// first would report every @eN read as "did not match" and the ref
	// reason would be unreachable (ADR-0064).
	if reason := admitStrategy(e.strategy); reason != "" {
		return core.EligibilityNone, reason
	}
	if !obs.Matched {
		return core.EligibilityNone, "selector_not_matched"
	}
	return core.EligibilityCandidate, "structural_css"
}

func (m *Manager) FinishRead(cmd core.CommandPayload, obs core.Observation, p core.ResponsePayload) *core.LearningInfo {
	l := &m.live
	l.begin()
	defer l.mu.Unlock()
	page := scopeOf(cmd.TabID, obs)
	var contextTips []core.Recommendation
	// Do not allocate an operation or consume the first recommendation
	// on a miss. The interactive continuation finishes the same read.
	if obs.Probe {
		if page.host == "" || page.view == "" || page.landmarks == "" {
			return nil
		}
		contextTips = m.recommend(page.host, &livePage{scope: page}, "", verifiedContext)
		if len(contextTips) == 0 {
			return nil
		}
	}
	strategy, strategyIssue := readStrategy(cmd)
	e := readEvidence{scope: page, strategy: strategy, strategyIssue: strategyIssue, ok: p.Status == "ok" && p.Error == ""}
	// A not-found error is still an attempt. The wording is classified the
	// same way failures are classified for the ledger (errCode), so the
	// wait:element timeout ("Element not found within 5000ms: ...") counts
	// like an immediate miss instead of being read as "never tried"
	// (ADR-0064).
	e.attempted = e.ok || errCode(p.Error) == "no_element" || errCode(p.Message) == "no_element"
	id, _ := cmd.Params["recallId"].(string)
	if rec := l.recalls[id]; rec != nil {
		if !e.ok {
			e.scope = rec.scope
		}
		if e.scope == rec.scope && (!e.ok || obs.Matched) {
			e.knowledge = rec.knowledge
			e.version = rec.version
			if e.attempted {
				outcome := OutcomeError
				if e.ok {
					outcome = OutcomeOK
				}
				m.recordKnowledge(KindAdoption, e.scope, e.knowledge, outcome)
			}
		}
	}
	e.eligibility, e.reason = classifyRead(cmd, obs, e)
	e.eligible = e.eligibility == core.EligibilityCandidate
	if !e.eligible {
		e.strategy = ReadStrategy{}
	}
	info := &core.LearningInfo{
		OperationID: issue(l.operations, "op_", e),
		Eligibility: e.eligibility,
		Reason:      e.reason,
	}
	prev := l.pages[cmd.TabID]
	if !e.ok {
		if strings.Contains(p.Error+p.Message, "Stale recall view") || strings.Contains(p.Error+p.Message, "stale documentId") {
			delete(l.pages, cmd.TabID)
			return info
		}
		if prev != nil {
			prev.failed = true
		}
		return info
	}
	if page.host == "" {
		delete(l.pages, cmd.TabID)
		return info
	}
	if prev == nil || prev.scope != page {
		if len(l.pages) >= maxTabs {
			clear(l.pages)
		}
		prev = &livePage{scope: page, prompted: make(map[ReadStrategy]bool)}
		l.pages[cmd.TabID] = prev
	}
	prev.expires = nowMs() + leaseDuration.Milliseconds()
	size := contentSize(cmd.Command, p.Data)
	if cmd.Command == "snapshot" {
		var d core.SnapshotResult
		_ = json.Unmarshal(p.Data, &d)
		size = utf8.RuneCountInString(d.Snapshot)
	}
	if id == "" && e.eligible && !prev.prompted[e.strategy] && len(prev.prompted) < 32 {
		switch {
		case prev.failed:
			info.Opportunity = "Did this strategy recover a failed read?"
		case prev.size > 0 && size > 0 && size*10 <= prev.size*3:
			info.Opportunity = "Did this smaller read still answer the question?"
		}
		if info.Opportunity != "" {
			prev.prompted[e.strategy] = true
		}
	}
	prev.failed = false
	prev.size = size
	if len(contextTips) > 0 {
		info.Recommendations = contextTips
		prev.shown = true
	} else if (!prev.shown || obs.Fallback) && cmd.Command == "snapshot" {
		info.Recommendations = m.recommend(page.host, prev, "", automaticTips)
		prev.shown = true
	}
	return info
}

// At landing the current content script has not attested a document yet.
func (m *Manager) LandingAdvice(host string, tab int, rawURL string) []core.Recommendation {
	l := &m.live
	l.begin()
	defer l.mu.Unlock()
	delete(l.pages, tab)
	if host == "" {
		return nil
	}
	if rawURL != "" {
		return m.recommend(host, &livePage{scope: pageScope{page: fingerprint(rawURL)}}, "", automaticTips)
	}
	return m.recommend(host, nil, "", automaticTips)
}

type recommendationMode int

const (
	automaticTips recommendationMode = iota
	verifiedContext
	manualSearch
)

func (m *Manager) recommend(host string, p *livePage, q string, mode recommendationMode) []core.Recommendation {
	manual := mode == manualSearch
	card, ok := m.store.Get(host)
	if !ok {
		return nil
	}
	var result []core.Recommendation
	budget := 1200
	for _, status := range []KnowledgeStatus{KnowledgeVerified, KnowledgeCandidate, KnowledgeSuspect} {
		if mode == verifiedContext && status != KnowledgeVerified {
			break
		}
		for _, k := range card.Knowledge {
			if k.Status != status || status == KnowledgeSuspect && !manual || !safeRead(k.Strategy) || !validPurpose(k.Purpose) {
				continue
			}
			if !strings.Contains(strings.ToLower(k.Purpose+" "+k.Strategy.Params.Selector), strings.ToLower(q)) {
				continue
			}
			if p != nil && (k.Applicability.Page != p.scope.page || p.scope.view != "" && p.scope.landmarks != k.Applicability.Landmarks) {
				continue
			}
			tip := core.Recommendation{Command: k.Strategy.Command, Purpose: k.Purpose, Status: string(k.Status), Selector: k.Strategy.Params.Selector}
			if p != nil && p.scope.view != "" {
				tip.ID = issue(m.live.recalls, "r_", readEvidence{scope: p.scope, strategy: k.Strategy, knowledge: k.ID, version: k.Version, status: k.Status})
			}
			raw, _ := json.Marshal(tip)
			if !manual {
				budget -= utf8.RuneCount(raw)
				if budget < 0 {
					return result
				}
			}
			if tip.ID != "" {
				m.recordKnowledge(KindRecommendation, p.scope, k.ID, "")
			}
			result = append(result, tip)
			if !manual && len(result) == 3 {
				return result
			}
		}
	}
	return result
}

func (m *Manager) ResolveRead(cmd *core.CommandPayload) error {
	l := &m.live
	l.begin()
	defer l.mu.Unlock()
	id, _ := cmd.Params["recallId"].(string)
	rec := l.recalls[id]
	page := l.pages[cmd.TabID]
	if rec == nil || page == nil || page.scope != rec.scope || rec.strategy.Command != cmd.Command {
		return &core.MemoryError{
			Code:    "unknown_recall",
			Message: "unknown or stale recall",
			Hint:    "Observe the target tab again with snapshot to get fresh recommendations.",
		}
	}
	for _, key := range []string{"selector", "filter", "expected"} {
		if cmd.Params[key] != nil {
			return &core.MemoryError{
				Code:    "recall_override",
				Message: "cannot override a recalled target",
				Hint:    "Pass recallId without selector, filter or expected, or run a separate selector read.",
			}
		}
	}
	if doc := cmd.Params["documentId"]; doc != nil && doc != rec.scope.document {
		return &core.MemoryError{
			Code:    "recall_document_mismatch",
			Message: "recall document mismatch",
			Hint:    "Observe the tab again before recalling.",
		}
	}
	c, ok := m.store.Get(rec.scope.host)
	if ok {
		for _, k := range c.Knowledge {
			if k.ID != rec.knowledge || k.Version != rec.version || k.Strategy != rec.strategy || k.Applicability.Page != rec.scope.page || k.Status == KnowledgeRetired || (k.Status == KnowledgeSuspect && rec.status != KnowledgeSuspect) || !safeRead(k.Strategy) || !validPurpose(k.Purpose) {
				continue
			}
			p := k.Strategy.Params
			cmd.Params["documentId"] = rec.scope.document
			cmd.Params["_view"] = rec.scope.view
			cmd.Params["_landmarks"] = rec.scope.landmarks
			cmd.Params["selector"] = p.Selector
			if p.Filter != "" {
				cmd.Params["filter"] = p.Filter
			}
			if _, set := cmd.Params["max_chars"]; !set && p.MaxChars > 0 {
				cmd.Params["max_chars"] = p.MaxChars
			}
			return nil
		}
	}
	return &core.MemoryError{
		Code:    "knowledge_superseded",
		Message: "knowledge deleted or superseded",
		Hint:    "Observe the tab again to get the current recommendation.",
	}
}

type feedbackResult struct {
	ID      string          `json:"knowledgeId,omitempty"`
	Status  KnowledgeStatus `json:"status,omitempty"`
	Counted bool            `json:"counted"`
}

func (m *Manager) MemoryRequest(cmd core.CommandPayload) (any, error) {
	l := &m.live
	l.begin()
	defer l.mu.Unlock()
	if cmd.Command == "memory:search" {
		host, _ := cmd.Params["host"].(string)
		query, _ := cmd.Params["query"].(string)
		host = Host(strings.TrimSpace(host))
		if host == "" {
			return nil, errors.New("provide a host")
		}
		page := l.pages[cmd.TabID]
		if page != nil && page.scope.host != host {
			page = nil
		}
		return core.LearningInfo{Recommendations: m.recommend(host, page, query, manualSearch)}, nil
	}
	id, _ := cmd.Params["operationId"].(string)
	e := l.operations[id]
	if e == nil {
		return nil, &core.MemoryError{
			Code:    "unknown_operation",
			Message: "unknown or expired operationId",
			Hint:    "Run snapshot, get_text or get_html again and pass the operationId from that read result.",
		}
	}
	if e.result != nil {
		return *e.result, nil
	}
	outcome, _ := cmd.Params["outcome"].(string)
	purpose, _ := cmd.Params["purpose"].(string)
	purpose = normalizePurpose(purpose)
	switch outcome {
	case "not_applicable", "unknown":
		m.recordKnowledge(KindFeedback, e.scope, e.knowledge, outcome)
		e.result = &feedbackResult{}
		return *e.result, nil
	case "success":
		if e.knowledge == "" {
			if !e.eligible {
				return nil, notLearnableError(e.reason)
			}
			if issue := purposeIssue(purpose); issue != "" {
				return nil, purposeError(issue)
			}
		} else if !e.ok {
			return nil, &core.MemoryError{
				Code:    "operation_failed",
				Message: "the recalled read failed, so success cannot be reported",
				Hint:    "Re-observe the page, or report invalid if the recalled strategy no longer matches under applicable conditions.",
			}
		}
	case "invalid":
		if e.knowledge == "" || !e.attempted {
			return nil, &core.MemoryError{
				Code:    "no_recall_evidence",
				Message: "invalid requires an attempted read that used a recalled strategy",
				Hint:    "Execute the recommendation via its recallId before reporting invalid; use not_applicable or unknown when unsure.",
			}
		}
	default:
		return nil, &core.MemoryError{
			Code:    "unsupported_outcome",
			Message: "outcome must be success, invalid, not_applicable or unknown",
			Hint:    "Pass one of success, invalid, not_applicable or unknown.",
		}
	}
	return m.applyFeedback(e, outcome, purpose)
}

// notLearnableError explains why a read cannot become a reusable strategy.
//
// Every reason the classifier can produce has its own wording and its own
// next step. One generic hint for all of them sent an agent that had a
// selector that matched nothing back to rewrite the CSS, which cannot fix a
// selector that was never going to match (ADR-0064).
func notLearnableError(reason string) *core.MemoryError {
	msg := "this read cannot be saved as a reusable strategy"
	hint := "Read a scoped target with structural CSS (such as tr.zA or tr[role=\"row\"]), check learningEligibility in the result, then submit success with that operationId."
	switch reason {
	case "whole_page":
		msg = "a whole-page snapshot has no reusable CSS selector"
		hint = "Read one scoped element instead (such as tr.zA), then submit success with that operationId."
	case "selector_required":
		msg = "this read named no target, so it has no selector to save"
		hint = "Read one scoped element with a structural selector, then submit success with that operationId."
	case "selector_not_matched":
		msg = "the selector matched no element on this page"
		hint = "Snapshot the page to find the target, read it with a selector that matches, then submit success with that operationId."
	case "selector_too_long":
		msg = "the selector is longer than the 128 characters a strategy may use"
		hint = "Shorten the selector to a structural one (such as tr.zA or tr[role=\"row\"]), then submit success with that operationId."
	case "ref_selector":
		msg = "@eN refs are bound to one document and cannot be saved as reusable strategies"
		hint = "Read the same target with a structural CSS selector instead, then submit success with that operationId."
	case "id_selector":
		msg = "ID selectors can identify a single business object and cannot be saved"
		hint = "Select the container by class or role instead (such as tr.zA), then submit success with that operationId."
	case "bare_tag":
		msg = "a bare tag selector is too broad to save as a scoped read strategy"
		hint = "Add a class or a role equality to the selector (such as tr.zA or tr[role=\"row\"]), then submit success with that operationId."
	case "non_structural_selector":
		msg = "this selector is not a structural CSS shape, so it cannot be saved"
		hint = "Use a compound structural selector (such as tr.zA or tr[role=\"row\"]), then submit success with that operationId."
	case "attribute_value":
		msg = "selector attribute values (other than standard ARIA roles such as [role=\"row\"]) cannot be saved"
		hint = "Select by class or role instead of by a page value, then submit success with that operationId."
	case "unsupported_command":
		msg = "only snapshot, gettext and gethtml reads can be saved as strategies"
		hint = "Run a scoped gettext or gethtml read, then submit success with that operationId."
	case "unsupported_filter":
		msg = "only the interactive and full content filters can be saved"
		hint = "Read the target again without a filter, or with filter=interactive, then submit success with that operationId."
	case "unsupported_max_chars":
		msg = "max_chars must be a whole number between 0 and 100000"
		hint = "Read the target again with a valid max_chars, then submit success with that operationId."
	case "unsupported_selector":
		msg = "the selector argument was not a string, so no selector can be read from it"
		hint = "Read the target again with a selector string, then submit success with that operationId."
	case "read_failed":
		msg = "a failed read cannot create a candidate strategy"
		hint = "Read the target again and submit success with the operationId of the read that worked."
	case "unsupported_scope":
		msg = "this page has no verifiable document and view identity"
		hint = "Take a snapshot of the page first, then read a scoped target and submit success with that operationId."
	case "expected_guard":
		msg = "reads guarded by expected target semantics cannot be saved as reusable strategies"
		hint = "Read the same target without an expected guard, then submit success with that operationId."
	case "unknown_recall":
		msg = "this recall is unknown or expired"
		hint = "Observe the target tab again with snapshot to get fresh recommendations."
	}
	return &core.MemoryError{
		Code:    "read_not_learnable",
		Reason:  reason,
		Message: msg,
		Hint:    hint,
	}
}

// purposeError explains why a purpose was refused.
//
// Each issue has its own wording, and an issue nobody has heard of gets a
// neutral one rather than the wording of a character rule it may not have
// failed (ADR-0064).
func purposeError(issue string) *core.MemoryError {
	switch issue {
	case "missing":
		return &core.MemoryError{
			Code:    "purpose_required",
			Reason:  "missing",
			Message: "a generic purpose is required to save a new strategy",
			Hint:    "Retry the same operationId with a short generic purpose, such as \"Read first conversation\" or \"读取第一封邮件\".",
		}
	case "too_long":
		return &core.MemoryError{
			Code:    "invalid_purpose",
			Reason:  issue,
			Message: "purpose must be 64 characters or fewer",
			Hint:    "Retry the same operationId with a shorter generic purpose, such as \"Read first conversation\".",
		}
	case "no_letters":
		return &core.MemoryError{
			Code:    "invalid_purpose",
			Reason:  issue,
			Message: "purpose must describe the read in words, not only numbers or punctuation",
			Hint:    "Retry the same operationId with a generic purpose such as \"Read first conversation\".",
		}
	case "identifier_like":
		return &core.MemoryError{
			Code:    "invalid_purpose",
			Reason:  issue,
			Message: "purpose must not contain long numbers, IDs or mixed letter-digit tokens",
			Hint:    "Retry the same operationId with a generic purpose such as \"Read first conversation\"; do not include thread IDs, order numbers or message IDs.",
		}
	case "disallowed_characters":
		return &core.MemoryError{
			Code:    "invalid_purpose",
			Reason:  issue,
			Message: "purpose may only contain letters (including Chinese), digits, spaces and ordinary sentence punctuation (no @, #, URLs, host names, markup or selectors)",
			Hint:    "Retry the same operationId with a generic purpose such as \"Read first conversation\"; do not include addresses, URLs, page text, names, accounts or message IDs.",
		}
	default:
		return &core.MemoryError{
			Code:    "invalid_purpose",
			Reason:  issue,
			Message: "the purpose was not admitted as a generic description of this read",
			Hint:    "Retry the same operationId with a generic purpose such as \"Read first conversation\".",
		}
	}
}

func (m *Manager) applyFeedback(e *readEvidence, outcome, purpose string) (any, error) {
	var result feedbackResult
	var problem error
	card, err := m.store.update(e.scope.host, func(c *SiteCard, _ bool) bool {
		for i := range c.Knowledge {
			k := &c.Knowledge[i]
			if k.Applicability.Page != e.scope.page || k.Applicability.Landmarks != e.scope.landmarks {
				continue
			}
			if e.knowledge == "" {
				if k.Strategy == e.strategy && k.Status != KnowledgeRetired {
					result = feedbackResult{k.ID, k.Status, false}
					return false
				}
				continue
			}
			if k.ID != e.knowledge || k.Version != e.version || k.Status == KnowledgeRetired {
				continue
			}
			counted := m.validate(k, e, outcome)
			result = feedbackResult{k.ID, k.Status, counted}
			return counted
		}
		if e.knowledge != "" {
			problem = &core.MemoryError{
				Code:    "knowledge_superseded",
				Message: "knowledge deleted or superseded",
				Hint:    "Observe the tab again to get the current recommendation.",
			}
			return false
		}
		if len(c.Knowledge) >= maxStrategies {
			c.Knowledge = slices.DeleteFunc(c.Knowledge, func(k KnowledgeEntry) bool { return k.Status == KnowledgeRetired })
		}
		if len(c.Knowledge) >= maxStrategies {
			problem = &core.MemoryError{
				Code:    "knowledge_limit",
				Message: "site knowledge limit reached",
				Hint:    "Retire unused strategies or remove the host card before adding more.",
			}
			return false
		}
		k := KnowledgeEntry{ID: "k_" + core.NewID(), Version: 1, Status: KnowledgeCandidate, Purpose: purpose, Strategy: e.strategy, Applicability: KnowledgeScope{Page: e.scope.page, Landmarks: e.scope.landmarks}}
		c.Knowledge = append(c.Knowledge, k)
		result = feedbackResult{k.ID, k.Status, true}
		return true
	})
	if err != nil {
		return nil, err
	}
	if problem != nil {
		return nil, problem
	}
	if card != nil {
		m.enqueueTrace(TraceRecord{Kind: KindCardRevision, AtMs: card.UpdatedAtMs, Revision: &CardRevision{Host: card.Host, Revision: card.Revision, Reason: "feedback", Summary: string(result.Status), AtMs: card.UpdatedAtMs}})
	}
	if result.Counted && e.knowledge != "" {
		m.recordKnowledge(KindFeedback, e.scope, result.ID, outcome)
	}
	e.result = &result
	return result, nil
}

func (m *Manager) validate(k *KnowledgeEntry, e *readEvidence, outcome string) bool {
	proof := fingerprint(fmt.Sprintf("%s/%d/%s/%s/%d", m.browserID, e.scope.tab, e.scope.document, k.ID, k.Version))
	v := &k.Evidence
	if slices.Contains(v.Validations, proof) {
		return false
	}
	v.Validations = append(v.Validations, proof)

	if outcome == "success" {
		v.Successes++
		v.ConsecutiveFailures = 0
		v.LastVerifiedAtMs = nowMs()
		k.Status = KnowledgeVerified
	} else {
		v.Failures++
		v.ConsecutiveFailures++
		k.Status = KnowledgeSuspect
		if v.ConsecutiveFailures >= 2 {
			k.Status = KnowledgeRetired
		}
	}
	return true
}

func (m *Manager) recordKnowledge(kind string, scope pageScope, id, outcome string) {
	m.enqueueTrace(TraceRecord{Kind: kind, AtMs: nowMs(), Host: scope.host, TabID: scope.tab, Browser: m.browserID, KnowledgeID: id, Outcome: outcome})
}
