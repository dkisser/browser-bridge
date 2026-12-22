// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// TestAriaRolesVocabulary pins the role vocabulary.
//
// The set is the WAI-ARIA 1.2 concrete roles plus the two 1.3 draft roles
// mark and suggestion. It is written out here rather than derived, because
// the point of the list is that it is closed: a role that is missing is a
// role the extension cannot learn from, and a role that is extra is a hole
// nobody has looked at (ADR-0065).
func TestAriaRolesVocabulary(t *testing.T) {
	want := []string{
		"alert", "alertdialog", "application", "article", "banner",
		"blockquote", "button", "caption", "cell", "checkbox", "code",
		"columnheader", "combobox", "complementary", "contentinfo",
		"definition", "deletion", "dialog", "directory", "document",
		"emphasis", "feed", "figure", "form", "generic", "grid", "gridcell",
		"group", "heading", "img", "insertion", "link", "list", "listbox",
		"listitem", "log", "main", "mark", "marquee", "math", "menu",
		"menubar", "menuitem", "menuitemcheckbox", "menuitemradio", "meter",
		"navigation", "none", "note", "option", "paragraph", "presentation",
		"progressbar", "radio", "radiogroup", "region", "row", "rowgroup",
		"rowheader", "scrollbar", "search", "searchbox", "separator", "slider",
		"spinbutton", "status", "strong", "subscript", "suggestion",
		"superscript", "switch", "tab", "table", "tablist", "tabpanel",
		"term", "textbox", "time", "timer", "toolbar", "tooltip", "tree",
		"treegrid", "treeitem",
	}
	got := make([]string, 0, len(ariaRoles))
	for role := range ariaRoles {
		got = append(got, role)
	}
	slices.Sort(got)
	sorted := slices.Clone(want)
	slices.Sort(sorted)
	if !slices.Equal(got, sorted) {
		t.Fatalf("ariaRoles = %v, want %v", got, sorted)
	}
	for _, role := range []string{"link", "strong", "mark", "suggestion"} {
		if !ariaRoles[role] {
			t.Errorf("ariaRoles is missing %q", role)
		}
	}
}

// TestStructuralSelectorWritingVariants covers the writing differences a
// browser accepts and the old text comparison refused (ADR-0065).
func TestStructuralSelectorWritingVariants(t *testing.T) {
	cases := []struct {
		sel, want string
	}{
		{`tr[role = "row"]`, ""},
		{`tr[ role="row"]`, ""},
		{`tr[role= "row"]`, ""},
		{`tr[role ="row"]`, ""},
		{`tr[ROLE="row"]`, ""},
		{`tr[Role="row"]`, ""},
		{`tr[role= row ]`, ""},
		{`div[ role = "listitem" ]`, ""},
		{`tr:has([role = "checkbox"])`, ""},
		// A value is case-sensitive in CSS, and HTML's list of
		// case-insensitively matched attributes does not include role, so
		// [role="ROW"] matches nothing on a page that says role="row".
		{`tr[role="ROW"]`, "non_structural_selector"},
		{`tr[Role='Row']`, "non_structural_selector"},
		// The `i` flag is how a case-insensitive match is asked for.
		{`tr[role="row" i]`, ""},
		{`tr[role="ROW" i]`, ""},
		// A writing difference that is not a role equality is still not a
		// shape this grammar accepts.
		{`tr[role~="row"]`, "non_structural_selector"},
		{`tr[role!="row"]`, "non_structural_selector"},
		{`tr[role == "row"]`, "non_structural_selector"},
		{`tr[ro le="row"]`, "non_structural_selector"},
		// A page value stays a page value whatever the spelling.
		{`tr[DATA-THREAD-ID="t-1"]`, "attribute_value"},
		{`tr[ data-thread-id = "t-1" ]`, "attribute_value"},
	}
	for _, tc := range cases {
		if got := structuralSelector(tc.sel); got != tc.want {
			t.Errorf("structuralSelector(%q) = %q, want %q", tc.sel, got, tc.want)
		}
	}
}

// TestAttributePresenceSelectorsRefused covers the presence form.
//
// ADR-0063 refused #some-id because ids identify one account, thread or
// record. A presence test on id, name, value or href matches the same
// objects, and a recall takes the first match, so the presence form is not
// admitted either (ADR-0065).
func TestAttributePresenceSelectorsRefused(t *testing.T) {
	for _, sel := range []string{"[id]", "[name]", "[value]", "[href]", "[data-x]", "[data-thread-id]", "tr[id]", "tr:has([data-thread-id])"} {
		if got := structuralSelector(sel); got != "non_structural_selector" {
			t.Errorf("structuralSelector(%q) = %q, want non_structural_selector", sel, got)
		}
	}
}

// TestPurposeAdmissionUnicode covers the purpose rules on text the ASCII
// rules got wrong (ADR-0065).
func TestPurposeAdmissionUnicode(t *testing.T) {
	cases := []struct {
		purpose, want string
	}{
		// A sentence with no spaces between its scripts is still a sentence.
		{"打开Chrome浏览器第3个标签页", ""},
		{"在PDF中查看第2页", ""},
		{"读取前 3 封邮件", ""},
		{"读取第一封邮件（含发件人、主题）", ""},
		// One stray digit in a word is a version or a count.
		{"Read OAuth2 token", ""},
		{"Read first 3 emails", ""},
		{"Read 2026-12-21 inbox", ""},
		{"Read the 15:30 meeting", ""},
		{"Read section 3.2.1", ""},
		// But ids are ids, however they are written.
		{"Read 12345-67890", "identifier_like"},
		{"Read 123456", "identifier_like"},
		{"Read 12345", "identifier_like"},
		{"Read 18f2-a9c", "identifier_like"},
		{"Read 18f2/a9c", "identifier_like"},
		{"Read thread 18f2a9c", "identifier_like"},
		{"Read order ORD12345", "identifier_like"},
		{"Read message 123456789", "identifier_like"},
		{"Read １８ｆ２ａ９ｃ", "identifier_like"},
		{"Read 订单 12345", "identifier_like"},
		// A host without its scheme is still a URL.
		{"Read www.example.com/mail", "disallowed_characters"},
		{"Read example.com", "disallowed_characters"},
		{"Read 192.168.1.1", "disallowed_characters"},
		// \p{N} is not only ASCII digits.
		{"Read page ①", ""},
		{"Read chapter Ⅻ", ""},
	}
	for _, tc := range cases {
		if got := purposeIssue(tc.purpose); got != tc.want {
			t.Errorf("purposeIssue(%q) = %q, want %q", tc.purpose, got, tc.want)
		}
	}
}

// TestPurposeNormalization checks that the two spellings of one purpose are
// judged the same (ADR-0065).
func TestPurposeNormalization(t *testing.T) {
	composed := "Read caf\u00e9"    // e + acute as one code point
	decomposed := "Read cafe\u0301" // e + combining acute
	if purposeIssue(composed) != purposeIssue(decomposed) {
		t.Fatalf("NFC and NFD spellings disagree: %q vs %q", purposeIssue(composed), purposeIssue(decomposed))
	}
	if purposeIssue(decomposed) != "" {
		t.Fatalf("purposeIssue(%q) = %q, want admitted", decomposed, purposeIssue(decomposed))
	}
	if got := normalizePurpose("  Read cafe\u0301  "); got != "Read caf\u00e9" {
		t.Fatalf("normalizePurpose = %q, want %q", got, "Read caf\u00e9")
	}
}

// TestTextSelectorReasonCodes separates a text selector from a bare tag
// (ADR-0065).
func TestTextSelectorReasonCodes(t *testing.T) {
	cases := []struct {
		sel, want string
	}{
		{"div", "bare_tag"},
		{"tr", "bare_tag"},
		{"h1", "bare_tag"},
		{"hello", "non_structural_selector"},
		{"inbox", "non_structural_selector"},
		{"secret message", "non_structural_selector"},
		// A custom element name is a tag, hyphen and all.
		{"my-widget", "bare_tag"},
	}
	for _, tc := range cases {
		if got := structuralSelector(tc.sel); got != tc.want {
			t.Errorf("structuralSelector(%q) = %q, want %q", tc.sel, got, tc.want)
		}
	}
}

// TestNotLearnableReasonWording checks that every reason the classifier can
// produce has its own wording and its own next step (ADR-0065).
func TestNotLearnableReasonWording(t *testing.T) {
	reasons := []string{
		"whole_page", "selector_required", "selector_not_matched",
		"selector_too_long", "ref_selector", "id_selector", "bare_tag",
		"non_structural_selector", "attribute_value", "unsupported_command",
		"unsupported_filter", "unsupported_max_chars", "unsupported_selector",
		"read_failed", "unsupported_scope", "expected_guard", "unknown_recall",
	}
	generic := notLearnableError("").Message
	seen := map[string]string{}
	for _, reason := range reasons {
		err := notLearnableError(reason)
		if err.Code != "read_not_learnable" || err.Reason != reason {
			t.Errorf("notLearnableError(%q) = %+v, want code read_not_learnable", reason, err)
		}
		if err.Message == "" || err.Hint == "" {
			t.Errorf("notLearnableError(%q) has an empty message or hint", reason)
		}
		if err.Message == generic {
			t.Errorf("notLearnableError(%q) reuses the generic wording", reason)
		}
		if other, dup := seen[err.Message]; dup {
			t.Errorf("notLearnableError(%q) shares its wording with %q", reason, other)
		}
		seen[err.Message] = reason
	}
}

// TestPurposeErrorWording checks that every issue has its own wording and
// that an unknown issue gets a neutral one (ADR-0065).
func TestPurposeErrorWording(t *testing.T) {
	issues := []string{"too_long", "no_letters", "identifier_like", "disallowed_characters"}
	seen := map[string]string{}
	for _, issue := range issues {
		err := purposeError(issue)
		if err.Code != "invalid_purpose" || err.Reason != issue {
			t.Errorf("purposeError(%q) = %+v, want code invalid_purpose", issue, err)
		}
		if err.Message == "" || err.Hint == "" {
			t.Errorf("purposeError(%q) has an empty message or hint", issue)
		}
		if other, dup := seen[err.Message]; dup {
			t.Errorf("purposeError(%q) shares its wording with %q", issue, other)
		}
		seen[err.Message] = issue
	}
	unknown := purposeError("something_new")
	if unknown.Code != "invalid_purpose" || unknown.Reason != "something_new" {
		t.Errorf("purposeError(unknown) = %+v", unknown)
	}
	if unknown.Message == purposeError("disallowed_characters").Message {
		t.Error("purposeError(unknown) reuses the disallowed_characters wording")
	}
	if missing := purposeError("missing"); missing.Code != "purpose_required" {
		t.Errorf("purposeError(missing) = %+v, want purpose_required", missing)
	}
}

// TestRefSelectorReasonSurvivesUnmatchedObservation checks that a ref read is
// reported as a ref.
//
// The extension reports matched=false for a ref selector, because a ref is
// not CSS and cannot be compared with querySelector (content.ts). The
// classifier therefore has to recognise the ref before it looks at the match
// flag, or the ref reason is unreachable in production (ADR-0065).
func TestRefSelectorReasonSurvivesUnmatchedObservation(t *testing.T) {
	m := newTestManager(t, "browser")
	obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001"}
	cmd := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"selector": "@e12"}}
	info := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
	if info == nil || info.Eligibility != core.EligibilityNone || info.Reason != "ref_selector" {
		t.Fatalf("FinishRead = %+v, want none/ref_selector", info)
	}
	_, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
		"operationId": info.OperationID, "outcome": "success", "purpose": "Read first row",
	}})
	var memoryErr *core.MemoryError
	if !errors.As(err, &memoryErr) || memoryErr.Reason != "ref_selector" {
		t.Fatalf("feedback error = %v, want ref_selector", err)
	}
}

// TestReadStrategyFieldTolerances checks that one bad field does not empty
// the whole strategy (ADR-0065).
func TestReadStrategyFieldTolerances(t *testing.T) {
	cases := []struct {
		name     string
		params   map[string]any
		selector string
		filter   string
		maxChars int
		issue    string
	}{
		{name: "all good", params: map[string]any{"selector": "tr.zA", "filter": "interactive", "max_chars": 120.0}, selector: "tr.zA", filter: "interactive", maxChars: 120},
		{name: "max_chars as string", params: map[string]any{"selector": "tr.zA", "max_chars": "120"}, selector: "tr.zA", issue: "unsupported_max_chars"},
		{name: "selector as number", params: map[string]any{"selector": 42.0}, issue: "unsupported_selector"},
		{name: "filter as number", params: map[string]any{"selector": "tr.zA", "filter": 7.0}, selector: "tr.zA", issue: "unsupported_filter"},
		{name: "fractional max_chars", params: map[string]any{"selector": "tr.zA", "max_chars": 12.5}, selector: "tr.zA", issue: "unsupported_max_chars"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			strategy, issue := readStrategy(core.CommandPayload{Command: "gettext", Params: tc.params})
			if issue != tc.issue {
				t.Fatalf("issue = %q, want %q", issue, tc.issue)
			}
			if strategy.Params.Selector != tc.selector || strategy.Params.Filter != tc.filter || strategy.Params.MaxChars != tc.maxChars {
				t.Fatalf("strategy = %+v, want selector %q filter %q max_chars %d", strategy.Params, tc.selector, tc.filter, tc.maxChars)
			}
		})
	}
	// A bad max_chars is reported as such, not as an unsupported command.
	m := newTestManager(t, "browser")
	obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001", Matched: true}
	cmd := core.CommandPayload{Command: "gettext", TabID: 1, Params: map[string]any{"selector": "tr.zA", "max_chars": "many"}}
	info := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok"})
	if info == nil || info.Reason != "unsupported_max_chars" {
		t.Fatalf("FinishRead = %+v, want none/unsupported_max_chars", info)
	}
}

// TestWaitElementTimeoutCountsAsAttempted checks that a wait:element timeout
// is an attempt (ADR-0065).
func TestWaitElementTimeoutCountsAsAttempted(t *testing.T) {
	m := newTestManager(t, "browser")
	obs := core.Observation{URL: "https://mail.example.com/#inbox", View: "v1", Document: "d1", Landmarks: "10001", Matched: true}
	cmd := core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{"selector": `tr[role="row"]`}}
	info := m.FinishRead(cmd, obs, core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"html":"row"}`)})
	if _, err := m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
		"operationId": info.OperationID, "outcome": "success", "purpose": "Read first row",
	}}); err != nil {
		t.Fatalf("candidate creation failed: %v", err)
	}

	// The search is a pull: it names the host and the page view, and it
	// hands out a recall id for the strategy it returns (ADR-0064).
	search, err := m.MemoryRequest(core.CommandPayload{Command: "memory:search", TabID: 1, Params: map[string]any{
		"host": "mail.example.com", "url": "https://mail.example.com/",
	}})
	if err != nil {
		t.Fatal(err)
	}
	pull, ok := search.(PullResult)
	if !ok {
		t.Fatalf("unexpected search result %T", search)
	}
	if len(pull.Strategies) != 1 {
		t.Fatalf("strategies = %+v", pull.Strategies)
	}
	recallCmd := core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{"recallId": pull.Strategies[0].RecallID}}
	if err = m.ResolveRead(&recallCmd); err != nil {
		t.Fatal(err)
	}
	// The extension's wait:element timeout wording.
	recallInfo := m.FinishRead(recallCmd, obs, core.ResponsePayload{Status: "error", Error: "Element not found within 5000ms: tr[role=\"row\"]"})
	_, err = m.MemoryRequest(core.CommandPayload{Command: "memory:feedback", Params: map[string]any{
		"operationId": recallInfo.OperationID, "outcome": "invalid",
	}})
	var memoryErr *core.MemoryError
	if errors.As(err, &memoryErr) && memoryErr.Code == "no_recall_evidence" {
		t.Fatalf("a wait:element timeout was not counted as an attempt: %v", err)
	}
}

// TestAdmissionParity checks that the admission rules have one answer.
//
// safeRead decides whether a stored strategy may still be recommended or
// recalled, and classifyRead decides whether a fresh read may become one.
// They used to be two copies of the same rules (ADR-0065).
func TestAdmissionParity(t *testing.T) {
	strategies := []struct {
		name     string
		strategy ReadStrategy
		want     string
	}{
		{"structural class", ReadStrategy{"gethtml", ReadParams{Selector: "tr.zA"}}, ""},
		{"role equality", ReadStrategy{"gethtml", ReadParams{Selector: `tr[role="row"]`}}, ""},
		{"whole page snapshot", ReadStrategy{"snapshot", ReadParams{}}, "whole_page"},
		{"no selector", ReadStrategy{"gettext", ReadParams{}}, "selector_required"},
		{"presence selector", ReadStrategy{"gethtml", ReadParams{Selector: "[id]"}}, "non_structural_selector"},
		{"text selector", ReadStrategy{"gethtml", ReadParams{Selector: "hello"}}, "non_structural_selector"},
		{"bare tag", ReadStrategy{"gethtml", ReadParams{Selector: "div"}}, "bare_tag"},
		{"id selector", ReadStrategy{"gethtml", ReadParams{Selector: "#thread-1"}}, "id_selector"},
		{"ref selector", ReadStrategy{"gethtml", ReadParams{Selector: "@e1"}}, "ref_selector"},
		{"attribute value", ReadStrategy{"gethtml", ReadParams{Selector: `tr[data-id="t-1"]`}}, "attribute_value"},
		{"long selector", ReadStrategy{"gethtml", ReadParams{Selector: "tr." + strings.Repeat("a", 130)}}, "selector_too_long"},
		{"bad filter", ReadStrategy{"gethtml", ReadParams{Selector: "tr.zA", Filter: "everything"}}, "unsupported_filter"},
		{"bad max_chars", ReadStrategy{"gethtml", ReadParams{Selector: "tr.zA", MaxChars: 200000}}, "unsupported_max_chars"},
		{"not a read", ReadStrategy{"click", ReadParams{Selector: "tr.zA"}}, "unsupported_command"},
	}
	// The landmarks are a precondition of learning now (ADR-0064), so the
	// observation carries them: without them every read would be refused
	// before the selector was ever looked at.
	scope := pageScope{host: "mail.example.com", document: "d1", view: "v1", landmarks: "10001"}
	for _, tc := range strategies {
		t.Run(tc.name, func(t *testing.T) {
			if got := admitStrategy(tc.strategy); got != tc.want {
				t.Fatalf("admitStrategy = %q, want %q", got, tc.want)
			}
			if got := safeRead(tc.strategy); got != (tc.want == "") {
				t.Fatalf("safeRead = %v, want %v", got, tc.want == "")
			}
			e := readEvidence{scope: scope, strategy: tc.strategy, ok: true}
			eligibility, reason := classifyRead(core.CommandPayload{Command: tc.strategy.Command}, core.Observation{Matched: true}, e)
			wantReason := tc.want
			want := core.EligibilityNone
			if tc.want == "" {
				want = core.EligibilityCandidate
				wantReason = "structural_css"
			}
			if reason != wantReason {
				t.Fatalf("classifyRead reason = %q, want %q", reason, wantReason)
			}
			if eligibility != want {
				t.Fatalf("classifyRead eligibility = %q, want %q", eligibility, want)
			}
		})
	}
}
