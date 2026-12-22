// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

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

// ariaRoles is the closed WAI-ARIA 1.2 set of concrete (non-abstract) role
// tokens. Because the spec fixes the vocabulary, [role="row"] describes page
// structure and can never carry a thread ID, account or message value.
var ariaRoles = map[string]bool{
	"alert": true, "alertdialog": true, "application": true, "article": true,
	"banner": true, "blockquote": true, "button": true, "caption": true,
	"cell": true, "checkbox": true, "code": true, "columnheader": true,
	"combobox": true, "complementary": true, "contentinfo": true,
	"definition": true, "deletion": true, "dialog": true, "directory": true,
	"document": true, "emphasis": true, "feed": true, "figure": true,
	"form": true, "generic": true, "grid": true, "gridcell": true,
	"group": true, "heading": true, "img": true, "insertion": true,
	"list": true, "listbox": true, "listitem": true, "log": true,
	"main": true, "mark": true, "marquee": true, "math": true,
	"menu": true, "menubar": true, "menuitem": true, "menuitemcheckbox": true,
	"menuitemradio": true, "meter": true, "navigation": true, "none": true,
	"note": true, "option": true, "paragraph": true, "presentation": true,
	"progressbar": true, "radio": true, "radiogroup": true, "region": true,
	"row": true, "rowgroup": true, "rowheader": true, "scrollbar": true,
	"search": true, "searchbox": true, "separator": true, "slider": true,
	"spinbutton": true, "status": true, "subscript": true, "suggestion": true,
	"superscript": true, "switch": true, "tab": true, "table": true,
	"tablist": true, "tabpanel": true, "term": true, "textbox": true,
	"time": true, "timer": true, "toolbar": true, "tooltip": true,
	"tree": true, "treegrid": true, "treeitem": true,
}

func isLowerAlpha(c byte) bool { return c >= 'a' && c <= 'z' }
func isAlpha(c byte) bool      { return isLowerAlpha(c) || (c >= 'A' && c <= 'Z') }
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }

func validAttrName(name string) bool {
	if len(name) < 1 || len(name) > 40 || !isLowerAlpha(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isLowerAlpha(name[i]) && name[i] != '-' {
			return false
		}
	}
	return true
}

func structuralAttr(inner string) string {
	eq := strings.IndexByte(inner, '=')
	if eq < 0 {
		if validAttrName(inner) {
			return ""
		}
		return "non_structural_selector"
	}
	name, raw := inner[:eq], inner[eq+1:]
	if name != "role" {
		return "attribute_value"
	}
	val := raw
	if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
		val = val[1 : len(val)-1]
	} else if strings.ContainsAny(val, `"'`) {
		return "attribute_value"
	}
	if !ariaRoles[val] {
		return "attribute_value"
	}
	return ""
}

// structuralSelector admits compound structural CSS only: an optional tag
// followed by classes, attribute-presence tests, standard ARIA role equality
// tests, and :has() of an attribute selector. It returns "" when admitted or
// a stable, page-free reason code (ADR-0063).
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
	if isLowerAlpha(sel[0]) {
		for i < len(sel) && (isLowerAlpha(sel[i]) || isDigit(sel[i]) || sel[i] == '-') {
			i++
		}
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
		return "bare_tag"
	}
	return ""
}

const maxPurposeRunes = 64

var (
	longDigitRun = regexp.MustCompile(`\p{N}{6,}`)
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

// purposeIssue checks a candidate purpose without retaining it (ADR-0063).
// Mechanical rules stop identifiers, accounts, URLs and markup; distinguishing
// a generic goal from a pure-letter name or page instruction remains the
// submitting agent's responsibility.
func purposeIssue(purpose string) string {
	p := strings.TrimSpace(purpose)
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
		case unicode.IsDigit(r), r == ' ', purposePunctuation[r]:
		default:
			return "disallowed_characters"
		}
	}
	if letters == 0 {
		return "no_letters"
	}
	if longDigitRun.MatchString(p) {
		return "identifier_like"
	}
	for _, tok := range strings.FieldsFunc(p, func(r rune) bool {
		return r == ' ' || purposePunctuation[r]
	}) {
		if len(tok) >= 6 && strings.IndexFunc(tok, func(r rune) bool { return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' }) >= 0 &&
			strings.IndexFunc(tok, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0 {
			return "identifier_like"
		}
	}
	return ""
}

func validPurpose(purpose string) bool { return purposeIssue(purpose) == "" }

func safeRead(s ReadStrategy) bool {
	p := s.Params
	return core.IsReadCommand(s.Command) && structuralSelector(p.Selector) == "" &&
		(p.Filter == "" || p.Filter == "interactive" || p.Filter == "full") && p.MaxChars >= 0 && p.MaxChars <= 100000
}
func readStrategy(cmd core.CommandPayload) ReadStrategy {
	var p ReadParams
	b, _ := json.Marshal(cmd.Params)
	if json.Unmarshal(b, &p) != nil {
		return ReadStrategy{}
	}
	return ReadStrategy{cmd.Command, p}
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
	s := e.strategy
	if !core.IsReadCommand(s.Command) {
		return core.EligibilityNone, "unsupported_command"
	}
	p := s.Params
	if p.Filter != "" && p.Filter != "interactive" && p.Filter != "full" {
		return core.EligibilityNone, "unsupported_filter"
	}
	if p.MaxChars < 0 || p.MaxChars > 100000 {
		return core.EligibilityNone, "unsupported_max_chars"
	}
	if p.Selector == "" {
		if cmd.Command == "snapshot" {
			return core.EligibilityNone, "whole_page"
		}
		return core.EligibilityNone, "selector_required"
	}
	if !obs.Matched {
		return core.EligibilityNone, "selector_not_matched"
	}
	if reason := structuralSelector(p.Selector); reason != "" {
		return core.EligibilityNone, reason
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
	e := readEvidence{scope: page, strategy: readStrategy(cmd), ok: p.Status == "ok" && p.Error == ""}
	e.attempted = e.ok || strings.HasPrefix(p.Error, "Element not found:") || strings.HasPrefix(p.Message, "Element not found:")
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
	purpose = strings.TrimSpace(purpose)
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

func notLearnableError(reason string) *core.MemoryError {
	msg := "this read cannot be saved as a reusable strategy"
	switch reason {
	case "whole_page":
		msg = "a whole-page snapshot has no reusable CSS selector"
	case "attribute_value":
		msg = "selector attribute values (other than standard ARIA roles such as [role=\"row\"]) cannot be saved"
	case "read_failed":
		msg = "a failed read cannot create a candidate strategy"
	case "unsupported_scope":
		msg = "this page has no verifiable document and view identity"
	case "expected_guard":
		msg = "reads guarded by expected target semantics cannot be saved as reusable strategies"
	case "ref_selector":
		msg = "@eN refs are bound to one document and cannot be saved as reusable strategies"
	case "id_selector":
		msg = "ID selectors can identify a single business object and cannot be saved"
	case "bare_tag":
		msg = "a bare tag selector is too broad to save as a scoped read strategy"
	case "unknown_recall":
		msg = "this recall is unknown or expired"
	}
	return &core.MemoryError{
		Code:    "read_not_learnable",
		Reason:  reason,
		Message: msg,
		Hint:    "Read a scoped target with structural CSS (such as tr.zA or tr[role=\"row\"]), check learningEligibility in the result, then submit success with that operationId.",
	}
}

func purposeError(issue string) *core.MemoryError {
	if issue == "missing" {
		return &core.MemoryError{
			Code:    "purpose_required",
			Reason:  "missing",
			Message: "a generic purpose is required to save a new strategy",
			Hint:    "Retry the same operationId with a short generic purpose, such as \"Read first conversation\" or \"读取第一封邮件\".",
		}
	}
	var msg string
	switch issue {
	case "too_long":
		msg = "purpose must be 64 characters or fewer"
	case "no_letters":
		msg = "purpose must describe the read in words, not only numbers or punctuation"
	case "identifier_like":
		msg = "purpose must not contain long numbers, IDs or mixed letter-digit tokens"
	default:
		msg = "purpose may only contain letters (including Chinese), digits, spaces and ordinary sentence punctuation (no @, #, URLs, markup or selectors)"
	}
	return &core.MemoryError{
		Code:    "invalid_purpose",
		Reason:  issue,
		Message: msg,
		Hint:    "Retry the same operationId with a generic purpose such as \"Read first conversation\"; do not include page text, names, accounts or message IDs.",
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
