// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"browser-bridge/internal/core"
)

// TestPurposeDigitsInWordsUnified pins the rule that ended the Chinese
// exemption.
//
// The rule is one line: three digits or fewer are a count or a version, a
// four-digit year is a year, and anything else with four digits or more is
// an identifier. The script of the word says nothing about it, so the same
// value has to be judged the same way however it is written — before this
// rule the judgment depended on how many Chinese characters sat next to the
// digits, and the refused spelling was a reason to write the admitted one
// (ADR-0065).
func TestPurposeDigitsInWordsUnified(t *testing.T) {
	cases := []struct {
		purpose, want string
	}{
		// The same value, two spellings, one judgment.
		{"Read 订单12345号", "identifier_like"},
		{"Read 订单 12345", "identifier_like"},
		{"读取订单12345号", "identifier_like"},
		{"读取订单 12345", "identifier_like"},
		{"Read 订单1234", ""},
		{"Read 订单 1234", ""},
		// A year is a year in every spelling.
		{"Read 2026 report", ""},
		{"读取 2026 年的报表", ""},
		{"订单2026年", ""},
		{"订单 2026 年", ""},
		// Counts and versions.
		{"Read 第3个", ""},
		{"Read 第12个", ""},
		{"Read 第123个", ""},
		{"Read 第123个邮件", ""},
		{"Read 100 items", ""},
		{"Read 500 rows", ""},
		{"Read OAuth2 token", ""},
		{"打开Chrome浏览器第3个标签页", ""},
		{"打开Chrome浏览器第123个标签页", ""},
		{"在PDF中查看第2页", ""},
		// Four digits or fewer are a count, a version or a year, in every
		// spelling.
		{"Read 第1234个", ""},
		{"Read 1234", ""},
		// Five digits or more are an id whatever they are attached to.
		{"Read 12345", "identifier_like"},
		{"Read 10000 items", "identifier_like"},
		{"Read 12345-67890", "identifier_like"},
		{"Read 1234-5678", "identifier_like"},
		{"Read 123-4567-8901", "identifier_like"},
	}
	for _, tc := range cases {
		if got := purposeIssue(tc.purpose); got != tc.want {
			t.Errorf("purposeIssue(%q) = %q, want %q", tc.purpose, got, tc.want)
		}
	}
}

// TestPurposeNumberShapes pins the three shapes that carry numbers without
// carrying an identifier, and the ones that look like them but are not.
func TestPurposeNumberShapes(t *testing.T) {
	cases := []struct {
		purpose, want string
	}{
		// Dates.
		{"Read 2026-12-21 inbox", ""},
		{"Read 12-25-2026 report", ""},
		{"Read 2026/12/21 inbox", ""},
		// Versions.
		{"Read section 3.2.1", ""},
		{"Read v1.2.3", ""},
		{"Read 1.0.0.1", ""},
		// Clock times.
		{"Read the 15:30 meeting", ""},
		{"Read 9:05 standup", ""},
		// The shape exemption is on the whole word, so a word that is a
		// date is a date and a word that merely contains one is not.
		{"Read 2026-12 inbox", ""},
		{"Read 订单 2026-12-21", ""},
		{"Read 订单2026-12-21号", "identifier_like"},
		// Addresses are not versions.
		{"Read 192.168.1.1", "disallowed_characters"},
		{"Read 127.0.0.1", "disallowed_characters"},
		{"Read 10.0.0.1", "disallowed_characters"},
		// A shape with a word around it is not a shape: the digits are a
		// value again.
		{"Read 订单2026-12-21号", "identifier_like"},
	}
	for _, tc := range cases {
		if got := purposeIssue(tc.purpose); got != tc.want {
			t.Errorf("purposeIssue(%q) = %q, want %q", tc.purpose, got, tc.want)
		}
	}
}

// TestPurposeDigitGroupThresholds pins how a group of digits is counted.
//
// The separators stay inside the word, so a hyphenated id cannot hide behind
// two harmless-looking halves.
func TestPurposeDigitGroupThresholds(t *testing.T) {
	cases := []struct {
		purpose, want string
	}{
		{"Read 12345-67890", "identifier_like"},
		{"Read 1234-5678", "identifier_like"},
		{"Read 123-4567-8901", "identifier_like"},
		{"Read 123456789", "identifier_like"},
		// A hex word is a digest or a short id whatever its separators.
		{"Read deadbeef", "identifier_like"},
		{"Read 18f2-a9c", "identifier_like"},
		{"Read １８ｆ２ａ９ｃ", "identifier_like"},
		{"Read some-thing", ""},
		{"Read 12345", "identifier_like"},
		{"Read 10000 items", "identifier_like"},
		// Four digits are a count or a year, not an id.
		{"Read 1234", ""},
		{"Read 2026 report", ""},
		{"读取 2026 年的报表", ""},
	}
	for _, tc := range cases {
		if got := purposeIssue(tc.purpose); got != tc.want {
			t.Errorf("purposeIssue(%q) = %q, want %q", tc.purpose, got, tc.want)
		}
	}
}

// TestPurposeHostShapedWords pins the file names the host-name rule refuses
// today.
//
// A word is a host name when one of its labels is a real top level domain,
// so the file extensions that are also top level domains are still refused
// ("README.md" is Moldova, "main.py" is Paraguay) while the ones that are not
// ("app.js", "config.json") are admitted. If the owner fills
// hostnameExemptions, this table follows.
func TestPurposeHostShapedWords(t *testing.T) {
	cases := []struct {
		word, want string
	}{
		// Not top level domains: admitted.
		{"app.js", ""},
		{"index.html", ""},
		{"config.json", ""},
		{"styles.css", ""},
		{"index.ts", ""},
		{"main.go", ""},
		{"my.file", ""},
		{"foo.bar.baz", ""},
		{"a.b.c", ""},
		// Top level domains: refused, whether they are read as a host or
		// as a file.
		{"README.md", "disallowed_characters"},
		{"main.py", "disallowed_characters"},
		{"index.sh", "disallowed_characters"},
		{"example.com", "disallowed_characters"},
		{"example.co", "disallowed_characters"},
	}
	for _, tc := range cases {
		if got := purposeIssue("Read " + tc.word); got != tc.want {
			t.Errorf("purposeIssue(%q) = %q, want %q", "Read "+tc.word, got, tc.want)
		}
	}
}

// TestPurposeHostInsideAWord pins the substring test.
//
// A Chinese purpose writes the host against the words around it. A rule that
// only recognised a whole word let the real host through in exactly that
// case, which is the leak the rule was written to stop.
func TestPurposeHostInsideAWord(t *testing.T) {
	cases := []struct {
		purpose, want string
	}{
		{"读取example.com的邮件", "disallowed_characters"},
		{"读取 example.com 的邮件", "disallowed_characters"},
		{"查看foo.com.cn的内容", "disallowed_characters"},
		{"读取192.168.1.1的配置", "disallowed_characters"},
		{"读取 192.168.1.1 的配置", "disallowed_characters"},
		{"Read the mail.example.com inbox", "disallowed_characters"},
		// A file name next to words is still a file name.
		{"读取config.json的配置", ""},
		{"读取app.js的代码", ""},
	}
	for _, tc := range cases {
		if got := purposeIssue(tc.purpose); got != tc.want {
			t.Errorf("purposeIssue(%q) = %q, want %q", tc.purpose, got, tc.want)
		}
	}
}

// TestSelectorCaseInsensitiveFlag pins the CSS case-insensitivity flag and
// the upper-case tag name ADR-0065 registers.
func TestSelectorCaseInsensitiveFlag(t *testing.T) {
	cases := []struct {
		sel, want string
	}{
		// A lower-case role value is the one a page actually carries.
		{`tr[role="row"]`, ""},
		{`tr[role=row]`, ""},
		// The `i` flag asks for a case-insensitive match, and the browser
		// supports it, so a value in any case is fine with it.
		{`tr[role="row" i]`, ""},
		{`tr[role="ROW" i]`, ""},
		{`tr[role=ROW i]`, ""},
		{`tr[ role = "row" i ]`, ""},
		{`tr:has([role="checkbox" i])`, ""},
		// Without the flag a value is case-sensitive, and HTML's list of
		// case-insensitively matched attributes does not include role. An
		// upper-case value would match nothing on a real page.
		{`tr[role="ROW"]`, "non_structural_selector"},
		{`tr[role="Row"]`, "non_structural_selector"},
		// The attribute name is a different matter: HTML lower-cases
		// attribute names, so [ROLE="row"] is the same attribute.
		{`tr[ROLE="row"]`, ""},
		// A flag that is not the case-insensitivity flag is a shape this
		// grammar does not accept, not a page value.
		{`tr[role="row" s]`, "non_structural_selector"},
		{`tr[role="row" x]`, "non_structural_selector"},
		// A value that contains the letter is a value.
		{`tr[role="row i"]`, "attribute_value"},
		// ADR-0065 registers the upper-case tag: the grammar takes a
		// lower-case tag, and the older implementation did too.
		{"DIV.zA", "non_structural_selector"},
		{"DIV", "non_structural_selector"},
	}
	for _, tc := range cases {
		if got := structuralSelector(tc.sel); got != tc.want {
			t.Errorf("structuralSelector(%q) = %q, want %q", tc.sel, got, tc.want)
		}
	}
}

// TestTopLevelDomainTable pins the table that tells a host name from a file
// name.
//
// The country code list is the IANA root zone, so a two-letter extension is
// a top level domain whenever that country code exists.
func TestTopLevelDomainTable(t *testing.T) {
	for _, tld := range []string{"com", "org", "net", "edu", "gov", "mil", "int", "md", "py", "sh", "ai", "co", "io", "me", "tv", "app", "dev", "xyz", "company"} {
		if !topLevelDomains[tld] {
			t.Errorf("topLevelDomains is missing %q", tld)
		}
	}
	for _, tld := range []string{"js", "ts", "go", "css", "json", "html", "baz", "file", "c"} {
		if topLevelDomains[tld] {
			t.Errorf("topLevelDomains has %q, which is not in the IANA root zone", tld)
		}
	}
	if len(hostnameExemptions) != 0 {
		t.Errorf("hostnameExemptions = %v, want empty until the owner fills it", hostnameExemptions)
	}
}

// TestStoredStrategyThatNoLongerPasses checks what happens to a card learned
// under the older rules.
//
// The rules moved; the card did not. A strategy that no longer passes the
// admission rules must not be recommended, must say so when it is recalled,
// and must leave a trace (ADR-0065).
func TestStoredStrategyThatNoLongerPasses(t *testing.T) {
	var logs []string
	m, err := New(Options{DataDir: t.TempDir(), BrowserID: "browser", Logf: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })

	const host = "mail.example.com"
	strategy := ReadStrategy{Command: "gethtml", Params: ReadParams{Selector: "tr:has([data-thread-id])"}}
	if _, seedErr := m.Store().update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge = append(c.Knowledge, KnowledgeEntry{
			ID: "k_old", Version: 1, Status: KnowledgeCandidate, Purpose: "Read first row",
			Strategy: strategy, Applicability: KnowledgeScope{Page: "inbox"},
		})
		return true
	}); seedErr != nil {
		t.Fatalf("seed card: %v", seedErr)
	}

	// It is not served any more: the landing carries a pointer, and a
	// pointer that counted this strategy would announce knowledge the pull
	// would never return (ADR-0064).
	if pointer := m.LandingPointer("navigate", host, 1); pointer != nil {
		t.Fatalf("pointer = %+v, want none", pointer)
	}
	// And the skip is on the record.
	if !slicesContains(logs, "no longer meets the admission rules") {
		t.Fatalf("logs = %v, want a record of the skipped strategy", logs)
	}

	// A recall of it says the rules changed, not that the card is gone.
	scope := pageScope{host: host, page: "inbox", document: "d1", view: "v1"}
	m.live.recalls["r_old"] = &readEvidence{scope: scope, strategy: strategy, knowledge: "k_old", version: 1, expires: nowMs() + 60000}
	m.live.pages[1] = &livePage{scope: scope, expires: nowMs() + 60000}
	cmd := core.CommandPayload{Command: "gethtml", TabID: 1, Params: map[string]any{"recallId": "r_old"}}
	err = m.ResolveRead(&cmd)
	var memoryErr *core.MemoryError
	if !errors.As(err, &memoryErr) {
		t.Fatalf("ResolveRead = %v, want a memory error", err)
	}
	if memoryErr.Code != "admission_changed" || memoryErr.Reason != "admission_changed" {
		t.Fatalf("ResolveRead error = %+v, want admission_changed", memoryErr)
	}
	if memoryErr.Message == "" || memoryErr.Hint == "" {
		t.Fatalf("ResolveRead error = %+v, want a message and a hint", memoryErr)
	}
}

// TestPullMatchesAdmission checks the pull path against the admission rules.
//
// The strategies the pull hands over and the strategies the landing pointer
// counts have to be the admissible ones: a pull that showed a strategy the
// service would refuse to run hands the agent something it cannot use, and
// a pointer that counted one would announce knowledge the pull would never
// return (ADR-0064, ADR-0065).
func TestPullMatchesAdmission(t *testing.T) {
	strategies := []ReadStrategy{
		{Command: "gethtml", Params: ReadParams{Selector: "tr.zA"}},
		{Command: "gethtml", Params: ReadParams{Selector: `tr[role="row"]`}},
		{Command: "gethtml", Params: ReadParams{Selector: "tr:has([data-thread-id])"}},
		{Command: "gethtml", Params: ReadParams{Selector: "[id]"}},
		{Command: "gethtml", Params: ReadParams{Selector: "#thread-1"}},
		{Command: "gethtml", Params: ReadParams{Selector: "div"}},
		{Command: "gethtml", Params: ReadParams{Selector: "hello"}},
	}
	m, err := New(Options{DataDir: t.TempDir(), BrowserID: "browser"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })

	const host = "mail.example.com"
	card := &SiteCard{Host: host, Revision: 1}
	for i, s := range strategies {
		card.Knowledge = append(card.Knowledge, KnowledgeEntry{
			ID: fmt.Sprintf("k_%d", i), Version: 1, Status: KnowledgeVerified,
			Purpose: fmt.Sprintf("Read row %d", i), Strategy: s,
			Applicability: KnowledgeScope{Page: ViewDigest(host, "/inbox"), Landmarks: "10001"},
		})
	}
	if _, seedErr := m.Store().update(host, func(c *SiteCard, _ bool) bool {
		c.Knowledge = card.Knowledge
		return true
	}); seedErr != nil {
		t.Fatalf("seed card: %v", seedErr)
	}

	pull, err := m.Pull(host, "https://mail.example.com/inbox")
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	served := map[string]bool{}
	for _, at := range pull.Strategies {
		served[at.Selector] = true
	}
	for _, s := range strategies {
		admitted := admitStrategy(s) == ""
		if served[s.Params.Selector] != admitted {
			t.Errorf("selector %q: served=%v, admitStrategy=%v", s.Params.Selector, served[s.Params.Selector], admitted)
		}
	}
	if !served["tr.zA"] {
		t.Fatalf("the pull dropped an admissible strategy: %+v", pull.Strategies)
	}
	// The pointer counts the same strategies the pull serves.
	stored, ok := m.Store().Get(host)
	if !ok {
		t.Fatal("the card is gone")
	}
	if count := StrategyCount(stored); count != len(pull.Strategies) {
		t.Errorf("the pointer counts %d strategies, the pull served %d", count, len(pull.Strategies))
	}
}

func slicesContains(list []string, want string) bool {
	for _, s := range list {
		if strings.Contains(s, want) {
			return true
		}
	}
	return false
}
