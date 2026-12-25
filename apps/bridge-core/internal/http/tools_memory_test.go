// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package http

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"browser-bridge/internal/memory"
)

// fakeMemories is a MemoryReader with canned answers, so these tests pin the
// tool's rendering and its honesty about missing things rather than the
// store's behaviour — which internal/memory already covers against real
// files.
//
// The pull is a field rather than a fixed answer because the pull is the
// tool's only input now (ADR-0064): what the tool does with it — pass the
// observed url through, render what came back, label the conditions
// unverified — is what these tests are about.
type fakeMemories struct {
	hosts  []string
	cards  map[string]*memory.SiteCard
	guides map[string]string

	readErr  error
	guideErr error

	// pull answers the pull. It defaults to an empty pull for the host.
	pull func(host, url string) (memory.PullResult, error)
	// asked records the (host, url) pairs the tool asked for, so a test can
	// assert the pull was keyed on the url the agent observed.
	asked []pullCall
}

// pullCall is one pull the tool asked for.
type pullCall struct{ host, url string }

func (f *fakeMemories) ListHosts() []string { return f.hosts }

func (f *fakeMemories) ReadCard(host string) (*memory.SiteCard, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	return f.cards[host], nil
}

func (f *fakeMemories) ReadGuide(host string) (string, error) {
	if f.guideErr != nil {
		return "", f.guideErr
	}
	return f.guides[host], nil
}

func (f *fakeMemories) GuidePath(host string) string {
	if f.guides[host] == "" {
		return ""
	}
	return "/data/guides/" + host + ".md"
}

func (f *fakeMemories) Pull(host, url string) (memory.PullResult, error) {
	f.asked = append(f.asked, pullCall{host, url})
	if f.pull != nil {
		return f.pull(host, url)
	}
	return memory.PullResult{Host: host, Note: "no strategies have been learned for this host yet"}, nil
}

func memoryTestServer(router *fakeRouter, reader MemoryReader) *MCPServer {
	return NewMCP(MCPOptions{
		Router:         router,
		Registry:       fakeRegistry{},
		DefaultTimeout: 10 * time.Second,
		Version:        "0.3.2",
		Memories:       reader,
	})
}

// managerMemories is a MemoryReader backed by the real memory.Manager, so
// the pull the tool makes is the daemon's own pull: the same scoping rule
// (a url narrows the answer to one page view) and the same recall ids, which
// are leases in the daemon's process.
//
// It exists because the pull is where ADR-0064's rule lives, and a canned
// pull would only prove that the tool renders what it is handed.
type managerMemories struct {
	m   *memory.Manager
	dir string
}

func (r managerMemories) ListHosts() []string { return r.m.Store().Hosts() }

func (r managerMemories) ReadCard(host string) (*memory.SiteCard, error) {
	return r.m.Store().Read(host)
}

func (r managerMemories) ReadGuide(host string) (string, error) {
	return memory.ReadGuide(r.dir, host)
}

func (r managerMemories) GuidePath(host string) string {
	return memory.GuidePath(r.dir, host)
}

func (r managerMemories) Pull(host, url string) (memory.PullResult, error) {
	return r.m.Pull(host, url)
}

// newManagerMemories starts a real manager over a temp data dir with one
// card holding two strategies: one scoped to the inbox page view, one to
// another page of the same host.
func newManagerMemories(t *testing.T) managerMemories {
	t.Helper()
	dir := t.TempDir()
	m, err := memory.New(memory.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	card := &memory.SiteCard{
		Host:        "mail.example.com",
		Revision:    3,
		UpdatedAtMs: 1_700_000_000_000,
		Identity:    memory.ViewIdentity,
		Knowledge: []memory.KnowledgeEntry{
			{
				ID: "k_inbox", Version: 1, Purpose: "Read the inbox list", Status: memory.KnowledgeVerified,
				Applicability:   memory.KnowledgeScope{Page: memory.ViewDigest("mail.example.com", "/u/0/inbox"), Landmarks: "nav,list"},
				Strategy:        memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "tr.zA"}},
				LastAdoptedAtMs: 1_700_000_500_000,
			},
			{
				ID: "k_sent", Version: 1, Purpose: "Read the sent folder", Status: memory.KnowledgeCandidate,
				Applicability: memory.KnowledgeScope{Page: memory.ViewDigest("mail.example.com", "/u/0/sent"), Landmarks: "nav"},
				Strategy:      memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "tr.zB"}},
			},
		},
	}
	if err := m.Store().Put(card); err != nil {
		t.Fatal(err)
	}
	return managerMemories{m: m, dir: dir}
}

// The listing reports what the store holds, and the rows carry the counts
// that still exist: the host, the revision, when it was updated and how many
// strategies it holds. The map, failure and procedure counts are gone — those
// tiers stopped being written (ADR-0064) — and a row that still carried them
// would be counting things that are no longer there.
func TestMemoryListReportsWhatTheStoreHolds(t *testing.T) {
	router := &fakeRouter{}
	srv := memoryTestServer(router, &fakeMemories{
		hosts: []string{"example.com", "news.example.org"},
		cards: map[string]*memory.SiteCard{
			"example.com":      {Host: "example.com", Revision: 3, UpdatedAtMs: 1_700_000_000_000},
			"news.example.org": {Host: "news.example.org", Revision: 1, UpdatedAtMs: 1_700_000_100_000},
		},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_list", map[string]any{}))

	var out memoryListResult
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("memory_list did not return JSON: %v\n%s", err, text)
	}
	rows := out.Hosts
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %+v", len(rows), rows)
	}
	if rows[0].Host != "example.com" || rows[0].Revision != 3 {
		t.Errorf("row[0] = %+v, want example.com at revision 3", rows[0])
	}
	if rows[0].UpdatedAt == "-" {
		t.Errorf("row[0].UpdatedAt = %q, want a real timestamp", rows[0].UpdatedAt)
	}
}

// The rows carry no map, failure or procedure count. Those tiers stopped
// being written, so a row that still counted them would be reporting a
// number about content that is not there.
func TestMemoryListRowsCarryNoMapFailureOrProcedureCounts(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		hosts: []string{"example.com"},
		cards: map[string]*memory.SiteCard{
			"example.com": {Host: "example.com", Revision: 3, UpdatedAtMs: 1_700_000_000_000},
		},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_list", map[string]any{}))

	var raw struct {
		Hosts []map[string]any `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatalf("memory_list did not return JSON: %v\n%s", err, text)
	}
	if len(raw.Hosts) != 1 {
		t.Fatalf("hosts = %d, want 1", len(raw.Hosts))
	}
	for key := range raw.Hosts[0] {
		switch key {
		case "host", "revision", "updatedAt", "strategies":
		default:
			t.Errorf("the row carries %q; a row carries the host, the revision, the update time and the strategy count only", key)
		}
	}
	for _, gone := range []string{"map", "failures", "procedures"} {
		if _, ok := raw.Hosts[0][gone]; ok {
			t.Errorf("the row still counts %q", gone)
		}
	}
}

func TestMemoryListOnAnEmptyStoreIsAValue(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_list", map[string]any{}))
	if !strings.Contains(text, "No strategies yet") {
		t.Errorf("empty store should say so, got:\n%s", text)
	}
}

// The pull is keyed on the url the agent observed — the url a snapshot
// reports — and on nothing else. The tab is a transient handle; a strategy
// belongs to a page view, not to a browser handle (ADR-0064).
func TestMemoryShowPullsWithTheURLTheAgentObserved(t *testing.T) {
	reader := &fakeMemories{}
	srv := memoryTestServer(&fakeRouter{}, reader)
	session := newTestClient(t, srv)

	callTool(t, session, "memory_show", map[string]any{
		"host": "example.com", "url": "https://example.com/u/0/inbox",
	})

	if len(reader.asked) != 1 {
		t.Fatalf("the reader was asked %d time(s), want once", len(reader.asked))
	}
	if reader.asked[0].host != "example.com" || reader.asked[0].url != "https://example.com/u/0/inbox" {
		t.Errorf("pull asked for %+v, want the host and the observed url", reader.asked[0])
	}
}

// A pull with a url returns the strategies scoped to that page view and
// nothing else: the other page's strategies are not applicable here, and
// offering them would be offering a read that does not match.
func TestMemoryShowWithAURLReturnsOnlyThatPageViewsStrategies(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, newManagerMemories(t))
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{
		"host": "mail.example.com", "url": "https://mail.example.com/u/0/inbox",
	}))

	if !strings.Contains(text, "tr.zA") {
		t.Errorf("the strategy scoped to the observed page is missing:\n%s", text)
	}
	if strings.Contains(text, "tr.zB") {
		t.Errorf("a strategy scoped to another page came back:\n%s", text)
	}
	if !strings.Contains(text, "/u/0/inbox") {
		t.Errorf("the pull does not name the page view it answered:\n%s", text)
	}
}

// A pull without a url returns every strategy the host has, and says so: the
// strategies are matched to no page, because no page was named.
func TestMemoryShowWithoutAURLReturnsEveryStrategyAndSaysMatchedToNoPage(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, newManagerMemories(t))
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{"host": "mail.example.com"}))

	if !strings.Contains(text, "tr.zA") || !strings.Contains(text, "tr.zB") {
		t.Errorf("the pull did not return every strategy for the host:\n%s", text)
	}
	if !strings.Contains(text, "matched to no page") {
		t.Errorf("the pull does not say the strategies are matched to no page:\n%s", text)
	}
}

// The conditions a strategy lists are the ones it requires, not ones that
// have been checked: a pull reads the store and nothing else. A reader who
// cannot tell a hypothesis from a fact will act on a stale one.
func TestMemoryShowLabelsTheConditionsAsUnverified(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, newManagerMemories(t))
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{
		"host": "mail.example.com", "url": "https://mail.example.com/u/0/inbox",
	}))

	if !strings.Contains(text, "conditions are unverified") {
		t.Errorf("the pull does not label the conditions unverified:\n%s", text)
	}
	if !strings.Contains(text, "conditions (unverified)") {
		t.Errorf("the conditions a strategy lists are not labelled unverified:\n%s", text)
	}
	if !strings.Contains(text, "path=/u/0/inbox") || !strings.Contains(text, "landmarks=nav,list") {
		t.Errorf("the pull does not list the structural conditions:\n%s", text)
	}
}

// A pull keyed on one host and pointed at another host's page is a caller
// mistake, and answering it with the other host's strategies would be a
// wrong answer that looks like an empty one.
func TestMemoryShowRefusesAURLThatNamesAnotherHost(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, newManagerMemories(t))
	session := newTestClient(t, srv)

	result := callTool(t, session, "memory_show", map[string]any{
		"host": "mail.example.com", "url": "https://other.example.com/u/0/inbox",
	})
	if !result.IsError {
		t.Errorf("a url from another host was accepted: %s", resultText(t, result))
	}
	if !strings.Contains(resultText(t, result), "different host") {
		t.Errorf("the refusal does not say what is wrong: %s", resultText(t, result))
	}
}

// The recall id is what executes the strategy, so it has to reach the agent.
func TestMemoryShowRendersTheRecallID(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		pull: func(host, url string) (memory.PullResult, error) {
			return memory.PullResult{
				Host:    host,
				View:    "/u/0/inbox",
				Matched: true,
				Strategies: []memory.StrategyAt{{
					RecallID:  "r_abc123",
					Command:   "gettext",
					Purpose:   "Read the inbox list",
					Status:    "verified",
					Selector:  "tr.zA",
					View:      "/u/0/inbox",
					Landmarks: "nav,list",
				}},
			}, nil
		},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{
		"host": "mail.example.com", "url": "https://mail.example.com/u/0/inbox",
	}))

	if !strings.Contains(text, "recall_id: r_abc123") {
		t.Errorf("the recall id did not reach the agent:\n%s", text)
	}
}

// A card that will not parse is reported with the reason, not hidden behind
// an empty answer — an agent must be able to tell "empty" from "broken"
// (ADR-0039).
func TestMemoryShowReportsACardThatWillNotParseAsAnError(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		pull: func(host, url string) (memory.PullResult, error) {
			return memory.PullResult{}, errors.New("unexpected EOF")
		},
	})
	session := newTestClient(t, srv)

	result := callTool(t, session, "memory_show", map[string]any{"host": "example.com"})
	if !result.IsError {
		t.Errorf("unreadable card was not an error: %s", resultText(t, result))
	}
	if !strings.Contains(resultText(t, result), "unexpected EOF") {
		t.Errorf("the reason was swallowed: %s", resultText(t, result))
	}
}

// A host with nothing learned is the normal state of the world and must not
// read as a failure — the skill tells the agent to carry on.
func TestMemoryShowWithoutStrategiesIsNotAnError(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{})
	session := newTestClient(t, srv)

	result := callTool(t, session, "memory_show", map[string]any{"host": "unknown.example"})
	if result.IsError {
		t.Errorf("a host with nothing learned reported as an error: %s", resultText(t, result))
	}
	text := resultText(t, result)
	if !strings.Contains(text, "no strategies have been learned for this host yet") {
		t.Errorf("the empty pull was not reported plainly:\n%s", text)
	}
}

// ADR-0033: guides are written at a human's request while strategies are
// earned by traffic, so a guide can legitimately arrive first and must still
// be served.
func TestMemoryShowServesAGuideWithNoStrategies(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		guides: map[string]string{"example.com": "# Layout\nThe body is #ContentBody."},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{"host": "example.com"}))

	if !strings.Contains(text, "The body is #ContentBody.") {
		t.Errorf("guide was dropped because no strategy existed:\n%s", text)
	}
	if !strings.Contains(text, "/data/guides/example.com.md") {
		t.Errorf("guide path missing:\n%s", text)
	}
}

func TestMemoryShowCarriesTheGuideAfterTheStrategies(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		guides: map[string]string{"example.com": "# Layout\nDismiss the cookie banner first."},
		pull: func(host, url string) (memory.PullResult, error) {
			return memory.PullResult{Host: host, Strategies: []memory.StrategyAt{{
				Command: "gettext", Purpose: "Read the inbox list", Status: "verified", Selector: "tr.zA",
			}}}, nil
		},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{"host": "example.com"}))

	if !strings.Contains(text, "[site guide]") {
		t.Errorf("guide section missing:\n%s", text)
	}
	if !strings.Contains(text, "Dismiss the cookie banner first.") {
		t.Errorf("guide prose missing:\n%s", text)
	}
	// The guide rides *after* the strategies: the strategies are the
	// machine's claim, the guide is commentary on it.
	if strings.Index(text, "site guide") < strings.Index(text, "tr.zA") {
		t.Errorf("the guide printed before the strategies:\n%s", text)
	}
}

// raw is the machine view; the guide's prose stays out of it (ADR-0033's
// budget argument) but its path travels so the reader knows to go and get it.
func TestMemoryShowRawIsTheStructuredPull(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		guides: map[string]string{"example.com": "# Layout\nSome prose."},
		pull: func(host, url string) (memory.PullResult, error) {
			return memory.PullResult{Host: host, Strategies: []memory.StrategyAt{{
				Command: "gettext", Purpose: "Read the inbox list", Status: "verified", Selector: "tr.zA",
			}}}, nil
		},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{"host": "example.com", "raw": true}))

	var out struct {
		Host      string            `json:"host"`
		Pull      memory.PullResult `json:"pull"`
		GuidePath string            `json:"guidePath"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("raw is not JSON: %v\n%s", err, text)
	}
	if out.Host != "example.com" || len(out.Pull.Strategies) != 1 {
		t.Errorf("raw payload = %+v, want the host and the pull", out)
	}
	if out.Pull.Strategies[0].Selector != "tr.zA" {
		t.Errorf("the pull lost the stored selector: %+v", out.Pull.Strategies[0])
	}
	if out.GuidePath != "/data/guides/example.com.md" {
		t.Errorf("raw guidePath = %q, want the path", out.GuidePath)
	}
	if strings.Contains(text, "Some prose.") {
		t.Errorf("raw carried the guide prose, which the budget argument excludes:\n%s", text)
	}
}

// Self-learning is optional; app.go comes up without a store when it will not
// open, and the tools must say that rather than fail obscurely.
func TestMemoryToolsReportDisabledLearning(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, nil)
	session := newTestClient(t, srv)

	for name, args := range map[string]map[string]any{
		"memory_list": {},
		"memory_show": {"host": "example.com"},
	} {
		result := callTool(t, session, name, args)
		if !result.IsError {
			t.Errorf("%s: disabled learning was not an error", name)
		}
		if !strings.Contains(resultText(t, result), "self-learning is disabled") {
			t.Errorf("%s: %s", name, resultText(t, result))
		}
	}
}

// The memory tools read the store, not the browser. A memory tool that went
// through dispatch would spend the browser's round trip on a file read.
func TestMemoryToolsNeverReachTheBrowser(t *testing.T) {
	router := &fakeRouter{}
	srv := memoryTestServer(router, &fakeMemories{
		hosts: []string{"example.com"},
		cards: map[string]*memory.SiteCard{"example.com": {Host: "example.com", Revision: 3}},
	})
	session := newTestClient(t, srv)

	callTool(t, session, "memory_list", map[string]any{})
	callTool(t, session, "memory_show", map[string]any{"host": "example.com"})

	if got := router.captured(); len(got) != 0 {
		t.Errorf("memory tools sent %d commands to the browser: %+v", len(got), got)
	}
}

// The schema is closed and these are the only tools with no tab_id or
// timeout_ms — the signal that they read the store and not the browser.
func TestMemorySchemasTakeNoTabOrTimeout(t *testing.T) {
	listSchema := toolInputSchemas["memory_list"]
	if listSchema.AdditionalProperties == nil || len(listSchema.Properties) != 0 {
		t.Errorf("memory_list should be a closed empty object, got %+v", listSchema.Properties)
	}
	show := toolInputSchemas["memory_show"]
	if show.AdditionalProperties == nil {
		t.Error("memory_show must stay closed (additionalProperties: false)")
	}
	for _, forbidden := range []string{"tab_id", "timeout_ms"} {
		if _, ok := show.Properties[forbidden]; ok {
			t.Errorf("memory_show must not accept %s — it does not drive the browser", forbidden)
		}
	}
	if _, ok := show.Properties["raw"]; !ok {
		t.Error("memory_show is missing the raw flag the skill's crystallize flow needs")
	}
	// The url is how the pull is narrowed to one page view, so it has to be
	// part of the contract.
	if _, ok := show.Properties["url"]; !ok {
		t.Error("memory_show must accept the url the agent observed")
	}
	// memory_search takes the same key, and no tab: a strategy is scoped to a
	// page view, not to a browser handle.
	search := toolInputSchemas["memory_search"]
	for _, forbidden := range []string{"tab_id", "timeout_ms"} {
		if _, ok := search.Properties[forbidden]; ok {
			t.Errorf("memory_search must not accept %s — it does not drive the browser", forbidden)
		}
	}
	if _, ok := search.Properties["url"]; !ok {
		t.Error("memory_search must accept the url the agent observed")
	}
}

// Guard the tool contract itself: a typo in a handler name would otherwise only
// show up as a missing tool at runtime.
func TestMemoryToolsAreRegistered(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{})
	session := newTestClient(t, srv)

	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	found := map[string]bool{}
	for _, tool := range list.Tools {
		found[tool.Name] = true
	}
	for _, name := range []string{"memory_list", "memory_show", "memory_search"} {
		if !found[name] {
			t.Errorf("%s is not in tools/list", name)
		}
	}
}

// #1: the tool is documented as the MCP equivalent of `bridge memory show`, so
// it has to normalise the host the way that command does. An agent holding a
// URL from pageinfo is the ordinary case, and an empty answer there reads as
// "never learned" while the strategies sit on disk.
//
// The bar is agreement with memory.Host, not perfection: a bare
// "example.com:8443" keeps its port there too, because url.Parse reads
// "example.com:" as a scheme. That is a pre-existing property of the
// normaliser both sides share, and changing it here would make the two
// interfaces disagree about the same host — which is the thing #1 is about.
func TestMemoryShowNormalisesTheHostLikeTheCLI(t *testing.T) {
	reader := &fakeMemories{
		pull: func(host, url string) (memory.PullResult, error) {
			return memory.PullResult{Host: host, Strategies: []memory.StrategyAt{{
				Command: "gettext", Purpose: "Read the inbox list", Status: "verified", Selector: "tr.zA",
			}}}, nil
		},
	}
	srv := memoryTestServer(&fakeRouter{}, reader)
	session := newTestClient(t, srv)

	inputs := []string{
		"example.com",
		"EXAMPLE.com",
		"https://example.com/news",
		"  example.com  ",
		"example.com/news",
	}
	for _, host := range inputs {
		callTool(t, session, "memory_show", map[string]any{"host": host})
	}
	if len(reader.asked) != len(inputs) {
		t.Fatalf("the reader was asked %d time(s), want %d", len(reader.asked), len(inputs))
	}
	for i, ask := range reader.asked {
		if ask.host != "example.com" {
			t.Errorf("host %q was pulled as %q; the tool must normalise the host the way the CLI does", inputs[i], ask.host)
		}
	}
}

// The degenerate case of the same thing: whitespace satisfies minLength:1, and
// "" is what normalises to, which safeFileName maps onto a "_" file.
func TestMemoryShowRejectsAHostThatNormalisesToNothing(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{})
	session := newTestClient(t, srv)

	result := callTool(t, session, "memory_show", map[string]any{"host": "   "})
	if !result.IsError {
		t.Errorf("blank host was not rejected: %s", resultText(t, result))
	}
	if !strings.Contains(resultText(t, result), "not a host name") {
		t.Errorf("blank host error is unclear: %s", resultText(t, result))
	}
}

// #3: a guide the human wrote failing to read must not cost the strategies,
// which is what this tool exists for. The CLI's printGuide said so first.
func TestMemoryShowKeepsTheStrategiesWhenTheGuideWillNotRead(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		guides:   map[string]string{"example.com": "# Layout"},
		guideErr: errors.New("permission denied"),
		pull: func(host, url string) (memory.PullResult, error) {
			return memory.PullResult{Host: host, Strategies: []memory.StrategyAt{{
				Command: "gettext", Purpose: "Read the inbox list", Status: "verified", Selector: "tr.zA",
			}}}, nil
		},
	})
	session := newTestClient(t, srv)

	result := callTool(t, session, "memory_show", map[string]any{"host": "example.com"})
	if result.IsError {
		t.Fatalf("an unreadable guide became a total failure: %s", resultText(t, result))
	}
	text := resultText(t, result)
	if !strings.Contains(text, "tr.zA") {
		t.Errorf("the strategies were dropped along with the guide:\n%s", text)
	}
	if !strings.Contains(text, "Warning:") || !strings.Contains(text, "permission denied") {
		t.Errorf("the guide failure was swallowed rather than warned about:\n%s", text)
	}
}

// #4: a store whose only card will not parse is not an empty store. Saying
// "No strategies yet" would send an agent to re-learn a site that is on disk.
func TestMemoryListDistinguishesABrokenStoreFromAnEmptyOne(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		hosts:   []string{"broken.example"},
		readErr: errors.New("unexpected EOF"),
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_list", map[string]any{}))
	var out memoryListResult
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("a broken store produced unparseable output: %v\n%s", err, text)
	}
	if len(out.Hosts) != 0 {
		t.Errorf("hosts = %+v, want none", out.Hosts)
	}
	if len(out.Unreadable) != 1 || out.Unreadable[0] != "broken.example" {
		t.Errorf("unreadable = %+v, want [broken.example]", out.Unreadable)
	}
}

// The same, with good rows alongside: the readable ones are the answer, the
// broken one is a caveat on them.
func TestMemoryListKeepsGoodRowsAndFlagsTheBrokenOne(t *testing.T) {
	r := &partialMemories{fakeMemories: fakeMemories{
		hosts: []string{"good.example", "broken.example"},
		cards: map[string]*memory.SiteCard{"good.example": {Host: "good.example", Revision: 2}},
	}}
	r.broken = map[string]bool{"broken.example": true}
	srv := memoryTestServer(&fakeRouter{}, r)
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_list", map[string]any{}))
	var out memoryListResult
	// The point of the object shape: the caveat has to survive a JSON parser,
	// which is exactly what appending prose after the closing bracket did not.
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("output does not parse, which is what the caveat used to break: %v\n%s", err, text)
	}
	if len(out.Hosts) != 1 || out.Hosts[0].Host != "good.example" {
		t.Errorf("the readable row was dropped: %+v", out.Hosts)
	}
	if len(out.Unreadable) != 1 || out.Unreadable[0] != "broken.example" {
		t.Errorf("unreadable = %+v, want [broken.example]", out.Unreadable)
	}
}

// partialMemories fails ReadCard for a named subset, which is the one case
// memory_list has to distinguish and fakeMemories cannot express.
type partialMemories struct {
	fakeMemories
	broken map[string]bool
}

func (p *partialMemories) ReadCard(host string) (*memory.SiteCard, error) {
	if p.broken[host] {
		return nil, errors.New("unexpected EOF")
	}
	return p.fakeMemories.ReadCard(host)
}

// #2: the same rule has to reach raw. Returning before the warning made raw the
// one place where "the guide would not read" and "there is no guide" produced
// identical bytes, and an agent told "no guide" skips the file that exists.
func TestMemoryShowRawAlsoWarnsAboutAnUnreadableGuide(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		guides:   map[string]string{"example.com": "# Layout"},
		guideErr: errors.New("permission denied"),
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{"host": "example.com", "raw": true}))
	if !strings.Contains(text, "permission denied") {
		t.Errorf("raw swallowed the guide failure, making it look like no guide exists:\n%s", text)
	}
	if strings.Contains(text, `"guidePath"`) {
		t.Errorf("raw advertised a guidePath it could not read the guide behind:\n%s", text)
	}
}

// A card whose host field is stale must still be listed under the key the store
// found it by, or memory_show would deny the very host memory_list just listed.
func TestMemoryListUsesTheStoreKeyNotTheCardsOwnHostField(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		hosts: []string{"example.com"},
		cards: map[string]*memory.SiteCard{"example.com": {Host: "", Revision: 7}},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_list", map[string]any{}))
	var out memoryListResult
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("parse: %v\n%s", err, text)
	}
	if len(out.Hosts) != 1 || out.Hosts[0].Host != "example.com" {
		t.Errorf("row = %+v, want host example.com", out.Hosts)
	}
}

// raw exists to be parsed, so the guide warning has to live inside the JSON.
// Appending it as prose — the first version of this — breaks the payload on
// exactly the case where there is something to report.
func TestMemoryShowRawStaysParseableWhenTheGuideFails(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		guides:   map[string]string{"example.com": "# Layout"},
		guideErr: errors.New("permission denied"),
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{"host": "example.com", "raw": true}))
	var out struct {
		Host       string            `json:"host"`
		Pull       memory.PullResult `json:"pull"`
		GuidePath  string            `json:"guidePath"`
		GuideError string            `json:"guideError"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("raw output does not parse, which is what the warning used to break: %v\n%s", err, text)
	}
	if out.GuideError == "" {
		t.Errorf("the guide failure is missing from the payload:\n%s", text)
	}
	if out.GuidePath != "" {
		t.Errorf("guidePath %q was advertised for a guide that would not read", out.GuidePath)
	}
}

// ADR-0028's rule is that a guide can be poisoned and the page wins. The MCP
// path is the mandated recall, so the sentence has to be there.
func TestMemoryShowStatesThatThePageWinsOverTheGuide(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{
		guides: map[string]string{"example.com": "dismiss the banner first"},
	})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_show", map[string]any{"host": "example.com"}))
	if !strings.Contains(text, "the page wins") {
		t.Errorf("the guide section dropped the anti-poisoning rule the CLI prints:\n%s", text)
	}
	if !strings.Contains(text, "human-curated") {
		t.Errorf("the guide section dropped the human-curated label the CLI prints:\n%s", text)
	}
}

// Everything else in this package is budgeted; the listing was not, and it
// grows with the number of hosts a long-running daemon has ever visited.
func TestMemoryListIsCapped(t *testing.T) {
	cards := map[string]*memory.SiteCard{}
	hosts := make([]string, 0, maxMemoryListRows+10)
	for i := 0; i < maxMemoryListRows+10; i++ {
		h := "host" + strings.Repeat("x", i%5) + strconv.Itoa(i) + ".example"
		hosts = append(hosts, h)
		cards[h] = &memory.SiteCard{Host: h, Revision: 1}
	}
	srv := memoryTestServer(&fakeRouter{}, &fakeMemories{hosts: hosts, cards: cards})
	session := newTestClient(t, srv)

	text := resultText(t, callTool(t, session, "memory_list", map[string]any{}))
	var out memoryListResult
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("parse: %v\n%s", err, text)
	}
	if len(out.Hosts) != maxMemoryListRows {
		t.Errorf("hosts = %d, want the cap %d", len(out.Hosts), maxMemoryListRows)
	}
	if out.Truncated == nil || out.Truncated.Dropped != 10 {
		t.Errorf("truncated = %+v, want 10 dropped", out.Truncated)
	}
}

// The disabled-learning error is prefixed "Tool '<name>' execution failed", so
// the name has to be a real tool.
func TestDisabledLearningErrorNamesTheToolThatWasCalled(t *testing.T) {
	srv := memoryTestServer(&fakeRouter{}, nil)
	session := newTestClient(t, srv)

	for name, args := range map[string]map[string]any{
		"memory_list": {},
		"memory_show": {"host": "example.com"},
	} {
		text := resultText(t, callTool(t, session, name, args))
		if !strings.Contains(text, "Tool '"+name+"' execution failed") {
			t.Errorf("%s reported under the wrong tool name: %s", name, text)
		}
	}
}
