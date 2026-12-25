// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package memory

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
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

// pageScope is where a read happened, or where a strategy is allowed to
// apply.
//
// The fields that decide applicability are host, page and landmarks: the host
// names the site, page is the digest of the Page View (host plus path, query
// and fragment dropped — ADR-0064), and landmarks are the structural presence
// mask the strategy was learned under. document and view are the extension's
// per-document and per-URL identities; they are what the *observation* side
// carries and what a pull-issued recall cannot know, so they are deliberately
// not part of the applicability test.
type pageScope struct {
	host, page, path, document, view, landmarks string
	tab                                         int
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
	// recallScope is the scope a recalled strategy was issued for, set even
	// when the observation did not fall inside it. It is what lets the
	// failure say "the strategy does not apply here" instead of "unknown
	// recall" (ADR-0064).
	recallScope pageScope
	hasRecall   bool
}

type livePage struct {
	scope    pageScope
	expires  int64
	size     int
	failed   bool
	prompted map[ReadStrategy]bool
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

// scopeOf is the observation's scope. The Page View is the host plus the path
// with the query and the fragment dropped (ADR-0064): the full-URL digest
// stops being identity, because a changed query string only ever cost recall
// and a fragment was never distinguishable from another fragment anyway.
func scopeOf(tab int, o core.Observation) pageScope {
	if o.Document == "" || o.View == "" || tab <= 0 {
		return pageScope{}
	}
	h, path, ok := ViewKey(o.URL)
	if !ok {
		return pageScope{}
	}
	return pageScope{host: h, page: ViewDigest(h, path), path: path, document: o.Document, view: o.View, landmarks: o.Landmarks, tab: tab}
}

// scopeMatches reports whether an observation falls inside the scope a recall
// was issued for: the same host, the same Page View and the same structural
// landmarks.
//
// The document and view ids are not part of the test, and that is the whole
// point of ADR-0064's "entry is no longer snapshot-first": a recall now comes
// from a pull of the store, which has never seen this tab's document.
func scopeMatches(rec, obs pageScope) bool {
	return rec.host != "" && rec.host == obs.host && rec.page == obs.page && rec.landmarks == obs.landmarks
}

// ariaRoles is the vocabulary a role attribute value may take: every concrete
// (non-abstract) role of WAI-ARIA 1.2, plus the two roles mark and suggestion
// that WAI-ARIA 1.3 has in draft.
//
// The vocabulary is closed either way, so [role="row"] describes page
// structure and can never carry a thread ID, account or message value. mark
// and suggestion are kept rather than dropped: they are 1.3 drafts, but a role
// token is still a fixed enum, so keeping them widens what can be learned
// without widening what can leak (ADR-0065).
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
// list does not know it (ADR-0065).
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
		// (ADR-0065).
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
	// The value may carry the CSS case-insensitivity flag: [role="row" i].
	// The flag is separated from the value by whitespace, so a value that
	// contains a space is not mistaken for one.
	insensitive := false
	if i := strings.LastIndexAny(val, " \t"); i >= 0 {
		flag := strings.TrimSpace(val[i+1:])
		switch {
		case strings.EqualFold(flag, "i"):
			insensitive = true
			val = strings.TrimSpace(val[:i])
		case flag != "" && !strings.ContainsAny(flag, `"'`):
			// Something else after the value: a shape this grammar does
			// not accept, not a page value.
			return "non_structural_selector"
		}
	}
	if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
		val = strings.TrimSpace(val[1 : len(val)-1])
	} else if strings.ContainsAny(val, `"'`) {
		return "attribute_value"
	}
	// A CSS attribute selector's value is case-sensitive unless the `i`
	// flag says otherwise, and HTML's list of attributes matched
	// case-insensitively does not include role. So [role="ROW"] matches
	// nothing on a page that says role="row": admitting it would admit a
	// selector that can never recall anything.
	if val != strings.ToLower(val) {
		if insensitive && ariaRoles[strings.ToLower(val)] {
			return ""
		}
		return "non_structural_selector"
	}
	if !ariaRoles[val] {
		return "attribute_value"
	}
	return ""
}

// structuralSelector admits compound structural CSS only: an optional tag
// followed by classes and standard ARIA role equality tests. It returns "" when
// admitted or a stable, page-free reason code (ADR-0063, ADR-0065).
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
		// selector carries page text (ADR-0065). Only a real element name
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
	// The ordinary shapes that carry numbers without carrying an identifier:
	// a date, a version, a clock time. They are recognised on the whole word
	// (see numberShape).
	dateShape    = regexp.MustCompile(`^(\d{4}[-/]\d{1,2}([-/]\d{1,2})?|\d{1,2}[-/]\d{1,2}[-/]\d{4})$`)
	versionShape = regexp.MustCompile(`^[vV]?\d{1,3}(\.\d{1,3}){1,3}$`)
	timeShape    = regexp.MustCompile(`^\d{1,2}:\d{2}(:\d{2})?$`)
	// A run of dot-separated labels inside a word, and a dotted number
	// inside a word. The host test is a substring test: a Chinese purpose
	// writes the host next to the words around it, and a rule that only
	// recognises a whole word lets the real host through whenever a
	// language does not put a space in front of it.
	hostCandidate = regexp.MustCompile(`(?i)[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+`)
	ipv4Candidate = regexp.MustCompile(`[0-9]{1,3}(\.[0-9]{1,3}){3}`)
	// Ordinary sentence punctuation in English and Chinese. Deliberately
	// excludes @ (accounts), # (IDs and CSS ids), = < > [ ] backtick, backslash,
	// braces, pipe (markup, selectors, templates) and control characters such
	// as newlines.
	purposePunctuation = map[rune]bool{
		'_': true, '-': true, '.': true, ',': true, '\'': true, '’': true,
		'"': true, '“': true, '”': true, '‘': true, '?': true, '!': true,
		':': true, ';': true, '(': true, ')': true, '/': true, '·': true,
		'，': true, '。': true, '、': true, '：': true, '；': true,
		'？': true, '！': true, '（': true, '）': true,
	}
)

// topLevelDomains is the set of top level domains a "label.TLD" shape is
// read as a host name by.
//
// A word that ends in a dot and two letters used to be a host name, which
// refused every file name whose extension looked like one ("app.js",
// "config.json"). The set of real top level domains is the boundary that
// tells a host name from a file name, and it is a list rather than a shape
// because the shape cannot tell them apart (ADR-0065).
var topLevelDomains = func() map[string]bool {
	out := map[string]bool{}
	for _, tld := range strings.Fields(topLevelDomainList) {
		out[tld] = true
	}
	return out
}()

// hostnameExemptions lists the last labels that are file extensions rather
// than top level domains, so that "main.go" would not be read as a host
// name.
//
// It is empty on purpose. Some extensions are real top level domains — .go is
// Go Island, .ts is Tsushima, .md is Moldova — so "main.go" and "index.ts"
// are still refused, and which of those are worth reading is the owner's
// call rather than the rule's. This table is where that call goes.
var hostnameExemptions = map[string]bool{}

// topLevelDomainList is every country code top level domain (the IANA root
// zone, alpha-2) plus the legacy and the common new generic ones.
//
// The country code list is the IANA one verbatim: those two-letter codes are
// real, and the two-letter file extensions that collide with them
// ("README.md", "main.py", "index.sh") are the price of that truth. The
// generic list is the common subset rather than all fifteen hundred, because
// a name that is mostly a file extension is not a host name either.
const topLevelDomainList = `
ac ad ae af ag ai al am ao aq ar as at au aw ax
az ba bb bd be bf bg bh bi bj bm bn bo br bs bt
bv bw by bz ca cc cd cf cg ch ci ck cl cm cn co
cr cu cv cw cx cy cz de dj dk dm do dz ec ee eg
er es et eu fi fj fk fm fo fr ga gb gd ge gf gg
gh gi gl gm gn gp gq gr gs gt gu gw gy hk hm hn
hr ht hu id ie il im in io iq ir is it je jm jo
jp ke kg kh ki km kn kp kr kw ky kz la lb lc li
lk lr ls lt lu lv ly ma mc md me mg mh mk ml mm
mn mo mp mq mr ms mt mu mv mw mx my mz na nc ne
nf ng ni nl no np nr nu nz om pa pe pf pg ph pk
pl pm pn pr ps pt pw py qa re ro rs ru rw sa sb
sc sd se sg sh si sj sk sl sm sn so sr ss st su
sv sx sy sz tc td tf tg th tj tk tl tm tn to tr
tt tv tw tz ua ug uk us uy uz va vc ve vg vi vn
vu wf ws ye yt za zm zw
com org net edu gov mil int info biz name pro aero coop museum jobs mobi
travel cat tel asia post xxx app dev io ai co me tv cc xyz blog site
online shop tech cloud page link space website live life world today news
media studio design agency digital company computer software systems
solutions services network email photo photos photography pictures pics
group team works tools zone expert center city global one top vip
wiki art bar bio cafe chat club coffee community cool fun
fashion film finance fit fitness flowers food football foundation gallery
games gift graphics guide guru health help house institute insure
international kitchen land lawyer limited management market menu money
ninja organic partners parts place plus press productions properties pub
recipes repair report rocks sale school science show singles social solar
store style support tips tours town toys trade training university
vacations ventures video villas vision watch
`

// normalizePurpose trims a purpose and puts it in NFC, so that the same text
// typed with and without combining marks is judged the same way and stored in
// one shape (ADR-0065).
func normalizePurpose(purpose string) string {
	return norm.NFC.String(strings.TrimSpace(purpose))
}

// isHexRune reports whether a rune is a hex digit, in ASCII or in the full
// width forms a keyboard produces when a shift key is held.
func isHexRune(r rune) bool {
	switch {
	case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		return true
	case r >= 0xFF10 && r <= 0xFF19, r >= 0xFF21 && r <= 0xFF26, r >= 0xFF41 && r <= 0xFF46:
		return true
	}
	return false
}

// hexWordLen returns the length of a word when the word is a hex word once
// its separators are removed, and 0 when it is not.
//
// "deadbeef" and "18f2-a9c" are the same kind of thing — a digest or a short
// id written in hex — and a separator does not make one of them less of one.
func hexWordLen(tok string) int {
	chars := 0
	for _, r := range tok {
		switch r {
		case '-', '_', '.', '/':
			continue
		}
		if !isHexRune(r) {
			return 0
		}
		chars++
	}
	return chars
}

// numberShape reports whether a word is one of the ordinary shapes that carry
// numbers without carrying an identifier: a date, a version or a clock time.
//
// The shape has to be the whole word. "订单2026-12-21号" is an order number
// written as a date, and a rule that cannot tell the two apart is a rule that
// lets an id through (ADR-0065).
func numberShape(tok string) bool {
	return dateShape.MatchString(tok) || versionShape.MatchString(tok) || timeShape.MatchString(tok)
}

// identifierLike reports whether a word looks like an identifier rather than
// a word of a sentence.
//
// The rule is one line: **four digits or fewer are a count, a version or a
// year, and five digits or more in one word are an identifier.** The script
// of the word says nothing about it, so "订单12345号" and "订单 12345" are
// judged the same way — a rule that judges them differently gives the
// mechanical check a way around it, because the refused spelling is a reason
// to write the one that passes.
//
// The count is over the whole word, so a separator cannot hide an id:
// "1234-5678" carries eight digits and "123-4567-8901" carries eleven. The
// threshold the review asked for — four digits in one group — sits inside
// that count: a hyphenated id with a four-digit group always carries five
// digits or more.
//
// The cost is that a short id with four digits or fewer is admitted in both
// spellings, and that a bare number of five digits or more is refused
// ("Read 10000 items"), because a purpose is a generic description and a
// number is not one (ADR-0065).
func identifierLike(tok string) bool {
	// A date, a version or a clock time carries numbers without carrying an
	// identifier.
	if numberShape(tok) {
		return false
	}
	digits := 0
	for _, r := range tok {
		if unicode.IsNumber(r) {
			digits++
		}
	}
	switch {
	case digits == 0:
		// A long hex word is a digest or a hash, never a purpose.
		return hexWordLen(tok) >= 8
	case digits <= 4:
		// A count, a version or a year ("第123个", "Read 100 items",
		// "Read 2026 report"), unless the word is a long hex one.
		return hexWordLen(tok) >= 7
	}
	return true
}

// isIPv4 reports whether a word is a network address.
//
// The address has to look like one: four dotted numbers, each in range and
// without a leading zero, and at least one of them with two digits or more.
// A dotted release tag ("1.0.0.1") has no such octet and is a version
// (ADR-0065).
func isIPv4(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 4 {
		return false
	}
	wide := false
	for _, p := range parts {
		if len(p) == 0 || len(p) > 3 {
			return false
		}
		if len(p) > 1 && p[0] == '0' {
			return false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n > 255 {
			return false
		}
		if len(p) > 1 {
			wide = true
		}
	}
	return wide
}

// hostLike reports whether a word contains a host name or an address.
//
// The test is a substring test, not a whole-word test. A Chinese purpose
// writes the host against the words around it ("读取example.com的邮件"), and a
// rule that only recognises a whole word lets the real host through
// whenever the language does not put a space in front of it — the leak was
// worse than the false rejection it was trying to avoid.
//
// A dotted run is a host name when its last label is a real top level
// domain. That is the boundary between "example.com" and "config.json", and
// it is a list because the shape cannot tell them apart (ADR-0065).
//
// The last label is the one that decides, so "a.b.c" and "foo.bar.baz" are
// judged the same way: neither ends in a top level domain, so neither is a
// host name.
func hostLike(tok string) bool {
	for _, cand := range hostCandidate.FindAllString(tok, -1) {
		labels := strings.Split(cand, ".")
		if len(labels) < 2 {
			continue
		}
		label := strings.ToLower(labels[len(labels)-1])
		if topLevelDomains[label] && !hostnameExemptions[label] {
			return true
		}
	}
	for _, cand := range ipv4Candidate.FindAllString(tok, -1) {
		if isIPv4(cand) {
			return true
		}
	}
	return false
}

// purposeIssue checks a candidate purpose without retaining it (ADR-0063,
// ADR-0065). Mechanical rules stop identifiers, accounts, URLs and markup;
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

// noteSkipped records that a stored strategy no longer passes the admission
// rules.
//
// The rules move, the cards do not: a strategy learned under an older version
// can stop being admissible, and a card that is silently dropped makes a
// recommendation disappear with no explanation at all. The skip is written to
// the log once per strategy, so "why did my recommendation stop showing up"
// has an answer (ADR-0065).
func (m *Manager) noteSkipped(host string, k KnowledgeEntry, reason string) {
	key := host + "/" + k.ID + "/" + reason
	if _, seen := m.skipped.LoadOrStore(key, struct{}{}); seen {
		return
	}
	m.logf("memory: knowledge %s on %s no longer meets the admission rules (%s); "+
		"it is not recommended or recalled and has to be learned again", k.ID, host, reason)
}

// admitStrategy is the one admission check (ADR-0065).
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
// command, which is not why the read failed (ADR-0065).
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
		if e.hasRecall {
			return core.EligibilityNone, "recall_scope_mismatch"
		}
		return core.EligibilityNone, "unknown_recall"
	}
	if !e.ok {
		return core.EligibilityNone, "read_failed"
	}
	if e.scope.host == "" || e.scope.document == "" || e.scope.view == "" {
		return core.EligibilityNone, "unsupported_scope"
	}
	// The landmarks are a necessary condition now, not a supporting one
	// (ADR-0064). A strategy without them could never be applied: the
	// execution check compares the stored mask against the page's own, and
	// an empty mask never matches a page that has one.
	if e.scope.landmarks == "" {
		return core.EligibilityNone, "landmarks_required"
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
	// reason would be unreachable (ADR-0065).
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
	strategy, strategyIssue := readStrategy(cmd)
	e := readEvidence{scope: page, strategy: strategy, strategyIssue: strategyIssue, ok: p.Status == "ok" && p.Error == ""}
	// A not-found error is still an attempt. The wording is classified the
	// same way failures are classified for the ledger (errCode), so the
	// wait:element timeout ("Element not found within 5000ms: ...") counts
	// like an immediate miss instead of being read as "never tried"
	// (ADR-0065).
	e.attempted = e.ok || errCode(p.Error) == "no_element" || errCode(p.Message) == "no_element"
	id, _ := cmd.Params["recallId"].(string)
	if rec := l.recalls[id]; rec != nil {
		e.hasRecall = true
		e.recallScope = rec.scope
		// A recall is only adopted inside the scope it was issued for. A
		// pull-issued recall names a Page View and a landmark mask, never a
		// document, so the test is the one scopeMatches defines.
		if !e.ok || scopeMatches(rec.scope, page) {
			e.knowledge = rec.knowledge
			e.version = rec.version
			e.status = rec.status
			if e.attempted {
				outcome := OutcomeError
				if e.ok {
					outcome = OutcomeOK
				}
				m.recordKnowledge(KindAdoption, page, e.knowledge, outcome)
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
		// A stale document means the page moved under the read, so the
		// tab's last observation is worthless. The "stale recall view"
		// half that used to sit here went with the recall-view
		// parameters (ADR-0064): nothing produces that error any more.
		if strings.Contains(p.Error+p.Message, "stale documentId") {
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
	return info
}

// LandingPointer is the memory pointer a landing carries.
//
// It is one fixed shape (ADR-0064): this host has learned read strategies,
// and here is how to pull them. It never carries the strategies themselves —
// the knowledge is pulled, and a landing that handed it over would be handing
// a claim about the site over inside an observation (ADR-0064's first rule).
//
// The strategies are counted rather than listed, because a count is the only
// part of the answer that cannot be wrong in a way that matters: the agent
// still has to pull to learn what they are.
func (m *Manager) LandingPointer(command, host string, tabID int) *core.MemoryPointer {
	l := &m.live
	l.begin()
	// A landing invalidates the tab's last observation: the page behind the
	// strategies is a different one now.
	delete(l.pages, tabID)
	l.mu.Unlock()
	if host == "" || !core.IsLandingCommand(command) {
		return nil
	}
	// The store read is deliberately off the lock. l.mu serialises every read
	// on the command path — FinishRead, ResolveRead and MemoryRequest all
	// hold it — and a landing happens on every navigate, so a JSON parse
	// taken under the lock would stall every read on the browser's path.
	card, ok := m.store.Get(host)
	if !ok || card == nil {
		return nil
	}
	m.noteUnadmissible(card)
	n := StrategyCount(card)
	if n == 0 {
		return nil
	}
	return &core.MemoryPointer{
		Host:       host,
		Strategies: n,
		Pull:       fmt.Sprintf("memory_show(host=%q)", host),
		Guide:      GuideExists(m.dataDir, host),
	}
}

// PullResult is what a pull answers: the host's read strategies for one Page
// View, each with its purpose, status, structural conditions, last-adopted
// time and command.
type PullResult struct {
	Host string `json:"host"`
	// View is the path the supplied URL named. Empty when the pull named no
	// page, in which case every strategy for the host is returned and
	// Matched is false.
	View string `json:"view,omitempty"`
	// Matched says whether the pull named a page at all. A pull without a
	// URL returns every strategy for the host, labelled as matched to no
	// page (ADR-0026's offline labelling, applied to strategies).
	Matched    bool         `json:"matched"`
	Strategies []StrategyAt `json:"strategies"`
	Note       string       `json:"note,omitempty"`
}

// StrategyAt is one read strategy as a pull shows it.
type StrategyAt struct {
	// RecallID executes this strategy. Empty for a store-only pull: the CLI
	// reads the store in its own process and cannot mint a lease the daemon
	// would accept, so it shows the stored structural selector instead
	// (ADR-0064's "or by its stored structural selector").
	RecallID string `json:"recallId,omitempty"`
	Command  string `json:"command"`
	Purpose  string `json:"purpose"`
	Status   string `json:"status"`
	Selector string `json:"selector"`
	Filter   string `json:"filter,omitempty"`
	MaxChars int    `json:"max_chars,omitempty"`
	// View is the path this strategy is scoped to, empty when the pull named
	// no page.
	View string `json:"view,omitempty"`
	// Landmarks is the structural presence mask the strategy was learned
	// under: a shape, never content.
	Landmarks string `json:"landmarks,omitempty"`
	// ConditionsVerified is always false. A pull checks nothing against a
	// page — it reads the store — so the conditions it lists are the ones
	// the strategy requires, not ones that have been confirmed.
	ConditionsVerified bool `json:"conditionsVerified"`
	// LastAdoptedAtMs is when the strategy was last recalled and adopted.
	LastAdoptedAtMs int64 `json:"lastAdoptedAt,omitempty"`
}

// pullView reduces the URL a caller supplied to the Page View it names.
//
// The host and the URL have to agree. A pull keyed on one host and pointed at
// another host's page is a caller mistake, and answering it with the other
// host's strategies would be a wrong answer that looks like an empty one.
func pullView(host, rawURL string) (view, path string, hasPage bool, err error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", "", false, nil
	}
	h, p, ok := ViewKey(rawURL)
	if !ok {
		return "", "", false, &core.MemoryError{
			Code:    "invalid_url",
			Message: "the url does not name an http page",
			Hint:    "Pass the url a snapshot reported, including the scheme.",
		}
	}
	if h != host {
		return "", "", false, &core.MemoryError{
			Code:    "host_mismatch",
			Message: "the url names a different host than the one asked for",
			Hint:    "Pull with the host the url belongs to.",
		}
	}
	return ViewDigest(host, p), p, true, nil
}

// usableStrategy reports whether an entry is one the store can serve.
//
// One predicate, so the pull and the landing pointer cannot drift: a pointer
// that counts strategies the pull would never return would announce
// knowledge the agent cannot reach, and ADR-0064's rule is that a strategy
// which is not applicable produces no signal at all.
//
// A strategy with no landmark condition is not usable. The landmarks are a
// necessary condition now (ADR-0064), and the execution check compares the
// stored mask against the page's own — an empty mask never matches a page
// that has one, so such an entry could never be applied.
//
// The admission rules are ADR-0065's, the same ones a candidate has to pass:
// a card learned under older rules can stop being admissible, and the reason
// is reported rather than swallowed.
//
// A card from before the Page View identity is not usable either: its
// strategies are scoped by a digest of the whole url, which matches no page
// view, so no pull could ever return one of them as a recallable strategy.
func usableStrategy(card *SiteCard, k KnowledgeEntry) bool {
	if card == nil || card.Identity != ViewIdentity {
		return false
	}
	if k.Status == KnowledgeRetired {
		return false
	}
	return admissionReason(k) == "" && k.Applicability.Landmarks != ""
}

// admissionReason is why a stored strategy no longer passes the admission
// rules, or "" when it does.
//
// The rules move, the cards do not, so a strategy learned under an older
// version can stop being admissible (ADR-0065).
func admissionReason(k KnowledgeEntry) string {
	if reason := admitStrategy(k.Strategy); reason != "" {
		return reason
	}
	if reason := purposeIssue(k.Purpose); reason != "" {
		return "purpose_" + reason
	}
	return ""
}

// StrategyCount is how many of a host's strategies are usable. It is what the
// landing's memory pointer counts.
func StrategyCount(card *SiteCard) int {
	if card == nil {
		return 0
	}
	n := 0
	for _, k := range card.Knowledge {
		if usableStrategy(card, k) {
			n++
		}
	}
	return n
}

// PointerNote is the fixed-shape pointer line a landing carries when the host
// has learned read strategies (ADR-0064).
//
// It is the CLI's rendering of the same pointer the MCP landing carries
// structurally: one shape, saying the host has learned something and how to
// pull it, and never carrying the strategies themselves.
func PointerNote(host string, strategies int, pull string) string {
	return fmt.Sprintf("[memory pointer] %s has %d learned read strategies — pull them with %s. The conditions they list are unverified until they match the page.",
		host, strategies, pull)
}

// strategiesFor is the host's usable read strategies, narrowed to one Page
// View when the pull named one.
func strategiesFor(card *SiteCard, view string, hasPage bool) []KnowledgeEntry {
	if card == nil {
		return nil
	}
	var out []KnowledgeEntry
	for _, k := range card.Knowledge {
		if !usableStrategy(card, k) {
			continue
		}
		if hasPage && k.Applicability.Page != view {
			continue
		}
		out = append(out, k)
	}
	return out
}

func strategyAt(k KnowledgeEntry, path string, hasPage bool) StrategyAt {
	at := StrategyAt{
		Command:            k.Strategy.Command,
		Purpose:            k.Purpose,
		Status:             string(k.Status),
		Selector:           k.Strategy.Params.Selector,
		Filter:             k.Strategy.Params.Filter,
		MaxChars:           k.Strategy.Params.MaxChars,
		Landmarks:          k.Applicability.Landmarks,
		ConditionsVerified: false,
		LastAdoptedAtMs:    k.LastAdoptedAtMs,
	}
	if hasPage {
		at.View = path
	}
	return at
}

// noteUnadmissible says, once per strategy, why a stored strategy is no
// longer served.
//
// The rules move, the cards do not: a strategy learned under an older version
// can stop being admissible, and a strategy that silently disappears leaves
// "why did my strategy stop showing up" with no answer (ADR-0065).
func (m *Manager) noteUnadmissible(card *SiteCard) {
	if card == nil {
		return
	}
	for _, k := range card.Knowledge {
		if reason := admissionReason(k); reason != "" {
			m.noteSkipped(card.Host, k, reason)
		}
	}
}

// Pull is the pull: the store's strategies for a host, and for one Page View
// when the caller names a URL.
//
// It is the only way memory reaches an agent (ADR-0064). The recall ids it
// mints are leases in this process, so they work for a read issued against
// any tab: the entry point is no longer snapshot-first, and a strategy whose
// scope is a Page View does not need an observation of that tab to be tried.
func (m *Manager) Pull(host, rawURL string) (PullResult, error) {
	return m.pull(host, rawURL, "")
}

// pull is the pull with an optional query filter.
//
// The store read is deliberately off the lock. l.mu serialises every read on
// the command path — FinishRead, ResolveRead and MemoryRequest all hold it —
// so a JSON parse taken under it would stall every read on the browser's
// path. Only the recall-id minting needs the lock, and that is a map write.
func (m *Manager) pull(host, rawURL, query string) (PullResult, error) {
	host = Host(strings.TrimSpace(host))
	if host == "" {
		return PullResult{}, &core.MemoryError{
			Code:    "host_required",
			Message: "provide a host",
			Hint:    "Pass the host the page belongs to, e.g. example.com.",
		}
	}
	view, path, hasPage, err := pullView(host, rawURL)
	if err != nil {
		return PullResult{}, err
	}
	res := PullResult{Host: host, View: path, Matched: hasPage}
	// Read, not Get: Get swallows the parse error, and a card that will not
	// parse then answers "nothing has been learned here" — the exact
	// confusion ADR-0039 records for memory_list, and the reason the CLI's
	// store-only pull and this one must not disagree.
	card, err := m.store.Read(host)
	if err != nil {
		return PullResult{}, err
	}
	if card == nil {
		res.Note = "no strategies have been learned for this host yet"
		return res, nil
	}
	m.noteUnadmissible(card)
	entries := strategiesFor(card, view, hasPage)
	// The query narrows the pull before anything is recorded. Filtering
	// afterwards would record a strategy the pull then discarded, and
	// "a strategy was handed to the agent" would be true of an entry the
	// agent never saw (ADR-0064).
	q := strings.TrimSpace(query)
	if q != "" {
		kept := make([]KnowledgeEntry, 0, len(entries))
		for _, k := range entries {
			if strategyMatchesQuery(k, q) {
				kept = append(kept, k)
			}
		}
		entries = kept
	}
	l := &m.live
	l.begin()
	defer l.mu.Unlock()
	for _, k := range entries {
		at := strategyAt(k, path, hasPage)
		// Every strategy the pull hands over is recorded, whether or not
		// the pull named a page: "a strategy was handed to the agent" is
		// true either way, and it is the one number in the trace that
		// tells a run that pulled from one that did not (ADR-0064).
		//
		// The recall id is minted only for a page-scoped pull: a recall
		// is checked against a page, and without one there is nothing to
		// check against. The entry by the stored structural selector has
		// no recall id either, which is why the trace cannot count an
		// execution by recall id alone.
		scope := pageScope{host: host}
		if hasPage {
			scope = pageScope{host: host, page: view, path: path, landmarks: k.Applicability.Landmarks}
			at.RecallID = issue(l.recalls, "r_", readEvidence{
				scope:     scope,
				strategy:  k.Strategy,
				knowledge: k.ID,
				version:   k.Version,
				status:    k.Status,
			})
		}
		m.recordKnowledge(KindRecommendation, scope, k.ID, "")
		res.Strategies = append(res.Strategies, at)
	}
	if q != "" && len(res.Strategies) == 0 {
		res.Note = "no strategy matches that query"
		return res, nil
	}
	if len(res.Strategies) == 0 {
		if hasPage {
			res.Note = "no strategy is scoped to this page; observe the page and read it directly"
		} else {
			res.Note = "no strategies have been learned for this host yet"
		}
	}
	return res, nil
}

// PullStore is the store-only half of a pull.
//
// The CLI reads the store in its own process and has to work with the service
// stopped (ADR-0039, ADR-0026), so it cannot mint a lease the daemon would
// accept. It shows the stored structural selector instead, which is the other
// half of ADR-0064's entry rule: a read whose strategy is already verified
// may be issued by Recall ID or by its stored structural selector.
func PullStore(store *Store, host, rawURL string) (PullResult, error) {
	host = Host(strings.TrimSpace(host))
	if host == "" {
		return PullResult{}, &core.MemoryError{
			Code:    "host_required",
			Message: "provide a host",
			Hint:    "Pass the host the page belongs to, e.g. example.com.",
		}
	}
	view, path, hasPage, err := pullView(host, rawURL)
	if err != nil {
		return PullResult{}, err
	}
	res := PullResult{Host: host, View: path, Matched: hasPage}
	card, err := store.Read(host)
	if err != nil {
		return res, err
	}
	for _, k := range strategiesFor(card, view, hasPage) {
		res.Strategies = append(res.Strategies, strategyAt(k, path, hasPage))
	}
	if len(res.Strategies) == 0 {
		if hasPage {
			res.Note = "no strategy is scoped to this page; observe the page and read it directly"
		} else {
			res.Note = "no strategies have been learned for this host yet"
		}
	}
	return res, nil
}

// ResolveRead binds a recalled strategy to the call that will execute it.
//
// The recall no longer needs an observation of the tab first (ADR-0064's
// "entry is no longer snapshot-first"): it names a Page View and a landmark
// mask, and the extension checks those against the page in hand before it
// reads anything (ADR-0055). What it still refuses is a caller overriding
// the target, and a strategy that has been retired or superseded since the
// pull.
func (m *Manager) ResolveRead(cmd *core.CommandPayload) error {
	l := &m.live
	l.begin()
	defer l.mu.Unlock()
	id, _ := cmd.Params["recallId"].(string)
	rec := l.recalls[id]
	if rec == nil {
		return &core.MemoryError{
			Code:    "unknown_recall",
			Message: "unknown or stale recall",
			Hint:    "Pull the host's strategies again to get a fresh recall id.",
		}
	}
	if rec.strategy.Command != cmd.Command {
		return &core.MemoryError{
			Code:    "recall_command_mismatch",
			Message: "this recall belongs to a different command",
			Hint:    "Run the command the pull listed for this strategy.",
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
	c, ok := m.store.Get(rec.scope.host)
	if ok {
		for _, k := range c.Knowledge {
			// A strategy that has become suspect is still served: the pull
			// is the only way in, and it hands out a lease for a suspect
			// strategy too. Refusing an older lease but accepting a newer
			// one for the same strategy would be arbitrary (ADR-0064).
			if k.ID != rec.knowledge || k.Version != rec.version || k.Strategy != rec.strategy || k.Applicability.Page != rec.scope.page || k.Status == KnowledgeRetired {
				continue
			}
			// The knowledge is still there. If it no longer passes the
			// admission rules, the rules moved and the card did not, so the
			// answer is not "deleted or superseded" (ADR-0065).
			if reason := admitStrategy(k.Strategy); reason != "" {
				m.noteSkipped(rec.scope.host, k, reason)
				return &core.MemoryError{
					Code:    "admission_changed",
					Reason:  "admission_changed",
					Message: "this recalled strategy no longer meets the current admission rules (" + reason + ") and has to be learned again",
					Hint:    "Read the same target with a structural CSS selector, then report success with that operationId to learn a new strategy.",
				}
			}
			if reason := purposeIssue(k.Purpose); reason != "" {
				m.noteSkipped(rec.scope.host, k, "purpose_"+reason)
				return &core.MemoryError{
					Code:    "admission_changed",
					Reason:  "admission_changed",
					Message: "this recalled strategy no longer meets the current admission rules (purpose " + reason + ") and has to be learned again",
					Hint:    "Read the same target with a structural CSS selector, then report success with that operationId to learn a new strategy.",
				}
			}
			p := k.Strategy.Params
			cmd.Params["selector"] = p.Selector
			if p.Filter != "" {
				cmd.Params["filter"] = p.Filter
			}
			if _, set := cmd.Params["max_chars"]; !set && p.MaxChars > 0 {
				cmd.Params["max_chars"] = p.MaxChars
			}
			// The applicability conditions travel with the call, and the
			// extension checks them before it reads anything: same host,
			// same path, same landmarks. Nothing here widens the read — the
			// selector is always present, so a scoped read stays scoped.
			cmd.Params["_recall"] = true
			cmd.Params["_landmarks"] = rec.scope.landmarks
			cmd.Params["_scope_host"] = rec.scope.host
			cmd.Params["_scope_path"] = rec.scope.path
			return nil
		}
	}
	return &core.MemoryError{
		Code:    "knowledge_superseded",
		Message: "knowledge deleted or superseded",
		Hint:    "Pull the host's strategies again.",
	}
}

type feedbackResult struct {
	ID      string          `json:"knowledgeId,omitempty"`
	Status  KnowledgeStatus `json:"status,omitempty"`
	Counted bool            `json:"counted"`
}

func (m *Manager) MemoryRequest(cmd core.CommandPayload) (any, error) {
	// The search is a pull, and a pull reads the store — so it runs before
	// the lock is taken, for the same reason the landing pointer's store read
	// does.
	if cmd.Command == "memory:search" {
		host, _ := cmd.Params["host"].(string)
		url, _ := cmd.Params["url"].(string)
		query, _ := cmd.Params["query"].(string)
		return m.pull(host, url, query)
	}
	l := &m.live
	l.begin()
	defer l.mu.Unlock()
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

// strategyMatchesQuery is the predicate a pull's query filters on: the
// strategy's purpose or its selector mentions it.
//
// It is stated on the stored entry rather than on the rendered strategy so
// the pull can decide what it hands over *before* it records anything. A
// filter that ran afterwards would record entries the pull then dropped.
func strategyMatchesQuery(k KnowledgeEntry, query string) bool {
	q := strings.ToLower(query)
	return strings.Contains(strings.ToLower(k.Purpose+" "+k.Strategy.Params.Selector), q)
}

// notLearnableError explains why a read cannot become a reusable strategy.
//
// Every reason the classifier can produce has its own wording and its own
// next step. One generic hint for all of them sent an agent that had a
// selector that matched nothing back to rewrite the CSS, which cannot fix a
// selector that was never going to match (ADR-0065).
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
	case "recall_scope_mismatch":
		msg = "this recalled strategy does not apply to the page it was executed on"
	case "landmarks_required":
		msg = "this read observed no page structure, so there is nothing to scope a strategy to"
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
// failed (ADR-0065).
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
				Hint:    "Pull the host's strategies again.",
			}
			return false
		}
		// The cap evicts rather than refuses (ADR-0064). A host that reaches
		// its cap loses the least recently adopted strategy, and the new
		// candidate is admitted. Refusing the candidate instead would make a
		// busy host permanently unlearnable, and the whole cap exists to
		// bound what a pull can return.
		if len(c.Knowledge) >= maxStrategies {
			c.Knowledge = slices.DeleteFunc(c.Knowledge, func(k KnowledgeEntry) bool { return k.Status == KnowledgeRetired })
		}
		if len(c.Knowledge) >= maxStrategies {
			oldest := -1
			for i := range c.Knowledge {
				if oldest < 0 || c.Knowledge[i].LastAdoptedAtMs < c.Knowledge[oldest].LastAdoptedAtMs {
					oldest = i
				}
			}
			if oldest >= 0 {
				c.Knowledge = slices.Delete(c.Knowledge, oldest, oldest+1)
			}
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
		// The minimal age ADR-0064 asks for: when this strategy was last
		// recalled and adopted. It is what a pull shows and what the cap
		// evicts by — and it is not a demotion, because silence never
		// changes a status.
		k.LastAdoptedAtMs = nowMs()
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
