// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser-bridge/internal/memory"
)

// `bridge memory show` is the pull an agent makes (ADR-0027, ADR-0064): it
// reads the store and renders the host's read strategies, scoped to a page
// view when the caller names the url it observed.
//
// It runs in its own process, so it cannot mint a recall id — a recall id is
// a lease in the running daemon. It shows the stored structural selector
// instead, and `bridge memory search` is the pull that does hand back recall
// ids, because it goes through the running service.

// memoryHome points the CLI at a scratch $BB_HOME.
func memoryHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("BB_HOME", dir)
	return dir
}

// mailCard is a card with two read strategies: one scoped to the inbox page
// view, one to another page of the same host.
func mailCard() *memory.SiteCard {
	return &memory.SiteCard{
		Host:        "mail.example.com",
		Revision:    7,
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
}

// seedCard stores a card for the host under a scratch $BB_HOME.
func seedCard(t *testing.T, home string, card *memory.SiteCard) {
	t.Helper()
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(card); err != nil {
		t.Fatal(err)
	}
}

// The pull is store-only: it shows the stored structural selector, and it
// cannot show a recall id — a recall id is a lease in the running daemon and
// this command is not it. An agent that acted on a recall id minted here
// would send the daemon an id it never issued.
func TestMemoryShowIsStoreOnlyAndShowsTheStoredSelector(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "tr.zA") {
		t.Errorf("the pull did not show the stored selector:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Read the inbox list") {
		t.Errorf("the pull did not show the strategy's purpose:\n%s", stdout)
	}
	for _, forbidden := range []string{"recall_id", "recallId", "r_"} {
		if strings.Contains(stdout, forbidden) {
			t.Errorf("the store-only pull handed back a recall id (%q):\n%s", forbidden, stdout)
		}
	}
}

// The url the agent observed — the url a snapshot reports — narrows the pull
// to that page view. The other page's strategies are not applicable here.
func TestMemoryShowWithAURLNarrowsThePullToThatPageView(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com", "https://mail.example.com/u/0/inbox")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "tr.zA") {
		t.Errorf("the strategy scoped to the observed page is missing:\n%s", stdout)
	}
	if strings.Contains(stdout, "tr.zB") {
		t.Errorf("a strategy scoped to another page came back:\n%s", stdout)
	}
	if !strings.Contains(stdout, "/u/0/inbox") {
		t.Errorf("the pull does not name the page view it answered:\n%s", stdout)
	}
}

// Without a url every strategy the host has comes back, and the pull says
// they are matched to no page — because no page was named.
func TestMemoryShowWithoutAURLReturnsEveryStrategyAndSaysMatchedToNoPage(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "tr.zA") || !strings.Contains(stdout, "tr.zB") {
		t.Errorf("the pull did not return every strategy for the host:\n%s", stdout)
	}
	if !strings.Contains(stdout, "matched to no page") {
		t.Errorf("the pull does not say the strategies are matched to no page:\n%s", stdout)
	}
}

// The conditions a strategy lists are the ones it requires, not ones that
// have been checked: a pull reads the store and nothing else.
func TestMemoryShowLabelsTheConditionsUnverified(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com", "https://mail.example.com/u/0/inbox")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "conditions are unverified") {
		t.Errorf("the pull does not label the conditions unverified:\n%s", stdout)
	}
	if !strings.Contains(stdout, "conditions (unverified)") {
		t.Errorf("the conditions a strategy lists are not labelled unverified:\n%s", stdout)
	}
}

// The guide is the strategies' missing half (ADR-0028), and `memory show` is
// the pull every recall path already makes, so the guide rides it (ADR-0033).
// The tests below pin when it appears: after the strategies, and even when
// there are no strategies — a host can have a guide before it has earned one.

const mailGuide = "# mail.example.com site guide\n\n## Layout\n- compose: button[aria-label=Compose]\n"

func writeMailGuide(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, "data", "guides")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mail.example.com.md"), []byte(mailGuide), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMemoryShowAppendsTheCuratedGuide(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())
	writeMailGuide(t, home)

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	for _, want := range []string{
		"tr.zA", // the strategies are still there
		"[site guide] mail.example.com",
		"data/guides/mail.example.com.md",
		"aria-label=Compose", // and the guide's own text
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("show with a guide is missing %q:\n%s", want, stdout)
		}
	}
	// The guide rides *after* the strategies: the strategies are the
	// machine's claim, the guide is commentary on it.
	if strings.Index(stdout, "site guide") < strings.Index(stdout, "tr.zA") {
		t.Errorf("the guide printed before the strategies:\n%s", stdout)
	}
}

// A guide can arrive before any strategy has been earned — guides are written
// at a human's request while strategies are earned — so it must still be
// served, and a host with nothing learned is a value, not a failure.
func TestMemoryShowWithoutStrategiesStillPrintsTheGuide(t *testing.T) {
	home := memoryHome(t)
	writeMailGuide(t, home)

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com")
	if err != nil {
		t.Fatalf("a host with nothing learned failed: %v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "aria-label=Compose") {
		t.Errorf("a host with a guide but no strategies must still hand back the guide:\n%s", stdout)
	}
	if !strings.Contains(stdout, "no strategies have been learned for this host yet") {
		t.Errorf("the empty pull was not reported plainly:\n%s", stdout)
	}
}

func TestMemoryShowWithoutAGuidePrintsNoGuideSection(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if strings.Contains(stdout, "site guide") {
		t.Errorf("a missing guide is the normal state and must print nothing:\n%s", stdout)
	}
}

// writeTestGuide writes a curated guide the way a human would, so a test can
// assert the JSON carries it.
func writeTestGuide(t *testing.T, dataDir, host, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dataDir, "guides"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(memory.GuidePath(dataDir, host), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// `bridge memory rm` is the escape hatch ADR-0031 §3 is built around: "a card
// has to be removable". It checked for the file by re-deriving the store's
// naming rule as host+".json", while the store escapes any host that needs it
// — ::1 is %3A%3A1, an underscore hostname is %5F. So the existence check
// looked for a file that was never written, and the command reported "no card
// for ::1" with the real card sitting right there.
//
// That is exactly the host set ADR-0032 newly admitted, so the two ADRs
// disagreed in practice: one said a card has to be removable, the other
// admitted hosts the escape hatch could not reach.
func TestMemoryRmRemovesACardWhoseHostNeededEscaping(t *testing.T) {
	home := memoryHome(t)
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	hosts := []string{"::1", "a_b.example.com", "mail.example.com"}
	for _, host := range hosts {
		if err = store.Put(&memory.SiteCard{Host: host}); err != nil {
			t.Fatal(err)
		}
		// The card is on disk, at the path the store names for it.
		if _, statErr := os.Stat(store.Path(host)); statErr != nil {
			t.Fatalf("seed %q: %v", host, statErr)
		}
	}

	for _, host := range hosts {
		if _, stderr, runErr := runCLI(t, "memory", "rm", host); runErr != nil {
			t.Errorf("bridge memory rm %s = %v\n%s", host, runErr, stderr)
		}
		if _, ok := store.Get(host); ok {
			t.Errorf("bridge memory rm %s left the card in place", host)
		}
	}
}

// A card that will not parse is a failure, not an empty host: an agent told
// "nothing learned here" would drive a site the bridge has in fact been
// learning, and the file that needs fixing would stay where it is.
func TestUnparseableCardIsReportedAsAFailure(t *testing.T) {
	home := memoryHome(t)
	store, err := memory.OpenStore(home + "/data")
	if err != nil {
		t.Fatal(err)
	}
	host := "a_b.example.com"
	if err = os.WriteFile(store.Path(host), []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, "memory", "show", host)
	if err == nil {
		t.Fatal("memory show on an unparseable card succeeded")
	}
	if !strings.Contains(stderr, host) {
		t.Errorf("the failure does not name the host whose card will not parse:\n%s", stderr)
	}
	if strings.Contains(stdout, "no strategies have been learned") {
		t.Errorf("a broken card was reported as an empty host:\n%s", stdout)
	}
}

// `--json` is a persistent root flag, so a subcommand that accepts it and
// ignores it is worse than one that lacks it: the caller has no way to tell.
//
// Both skills name `bridge memory show <host> --json` as *the* way an agent
// pulls (ADR-0027 — at coding time nothing has been injected, so the pull is
// the only way to get it), and an agent piping that command into a JSON parser
// was getting the human rendering. `history` and `rm` had the same gap.
func TestEveryMemorySubcommandHonoursJSON(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())
	writeTestGuide(t, home+"/data", "mail.example.com", "# mail\n\nLayout notes.\n")

	for _, args := range [][]string{
		{"memory", "show", "mail.example.com", "--json"},
		{"memory", "list", "--json"},
		{"memory", "history", "mail.example.com", "--json"},
		{"memory", "rm", "mail.example.com", "--json"},
	} {
		t.Run(args[1], func(t *testing.T) {
			stdout, stderr, err := runCLI(t, args...)
			_ = stderr
			// rm removes the card, so it is the last case to run; the others
			// tolerate its absence, and every one is asserted on shape only.
			if err != nil && args[1] != "rm" {
				t.Fatalf("%v: %v\n%s", args, err, stderr)
			}
			var out any
			if uerr := json.Unmarshal([]byte(stdout), &out); uerr != nil {
				t.Errorf("%v printed something that is not JSON: %v\n%s", args, uerr, stdout)
			}
		})
	}
}

// The pull an agent actually makes has to carry the content, not just be
// parseable. The pull is the stored strategies and the guide is the
// human-curated prose, so a single command gives the agent both halves.
func TestMemoryShowJSONCarriesThePullAndTheGuide(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())
	writeTestGuide(t, home+"/data", "mail.example.com", "Layout notes.\n")

	stdout, stderr, err := runCLI(t, "memory", "show", "mail.example.com", "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var out struct {
		Host      string            `json:"host"`
		Pull      memory.PullResult `json:"pull"`
		Guide     *string           `json:"guide"`
		GuidePath string            `json:"guidePath"`
	}
	if err = json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if out.Host != "mail.example.com" {
		t.Errorf("host = %q", out.Host)
	}
	if len(out.Pull.Strategies) == 0 {
		t.Fatal("the pull came back with no strategies; the agent gets nothing to select from")
	}
	if out.Pull.Strategies[0].Selector != "tr.zA" {
		t.Errorf("the pull lost the stored selector: %+v", out.Pull.Strategies[0])
	}
	if out.Guide == nil || *out.Guide != "Layout notes.\n" {
		t.Errorf("guide = %v, want the curated prose", out.Guide)
	}
	if out.GuidePath == "" {
		t.Error("guidePath is empty, so the agent cannot open the file itself")
	}
}

// "A host with nothing learned is a normal answer — continue without it." The
// skill says so, so in JSON mode a missing host is a value and the command
// succeeds.
func TestMemoryShowJSONTreatsAMissingHostAsAValue(t *testing.T) {
	memoryHome(t)
	stdout, stderr, err := runCLI(t, "memory", "show", "nothing.example.com", "--json")
	if err != nil {
		t.Fatalf("a host with nothing learned failed in JSON mode, but the skill says to continue: %v\n%s", err, stderr)
	}
	var out struct {
		Pull memory.PullResult `json:"pull"`
	}
	if err = json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if len(out.Pull.Strategies) != 0 {
		t.Errorf("strategies = %+v, want none", out.Pull.Strategies)
	}
}

// The list row is named after what it counts.
//
// `bridge memory list --json` and the MCP `memory_list` emit the same row, and
// the number in it is the number of read strategies the host has — not the
// site knowledge, which would also cover the human-written guide (GLOSSARY.md).
// The two surfaces agreeing on the name is what keeps an agent from learning
// one interface and having to re-learn the shape on the other.
func TestMemoryListJSONCountsStrategies(t *testing.T) {
	home := memoryHome(t)
	seedCard(t, home, mailCard())

	stdout, stderr, err := runCLI(t, "--json", "memory", "list")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("the list did not return JSON: %v\n%s", err, stdout)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1:\n%s", len(rows), stdout)
	}
	count, ok := rows[0]["strategies"]
	if !ok {
		t.Errorf("the row does not carry the strategy count: %v", rows[0])
	} else if n, _ := count.(float64); int(n) != 2 {
		t.Errorf("strategies = %v, want 2", count)
	}
	if _, ok := rows[0]["knowledge"]; ok {
		t.Errorf("the row still counts the site knowledge under the old name: %v", rows[0])
	}
}
