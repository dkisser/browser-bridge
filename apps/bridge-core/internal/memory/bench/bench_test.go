// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package bench

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser-bridge/internal/memory"
)

func TestRunAllIsDeterministic(t *testing.T) {
	// The whole reason for a fixture rather than a live site. If two runs
	// differ, a change in the trend is a change in the weather and the numbers
	// mean nothing.
	a, err := RunAll(t.TempDir(), 5)
	if err != nil {
		t.Fatal(err)
	}
	b, err := RunAll(t.TempDir(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != len(b) {
		t.Fatalf("run lengths differ: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("result %d differs:\n off/on run: %+v\n second:    %+v", i, a[i], b[i])
		}
	}
}

func TestStrategySavesCalls(t *testing.T) {
	results, err := RunAll(t.TempDir(), 6)
	if err != nil {
		t.Fatal(err)
	}
	reports := Summarize(results)
	if len(reports) != len(Tasks())*2 {
		t.Fatalf("got %d reports for %d tasks; every task needs both arms", len(reports), len(Tasks()))
	}

	byTask := map[string]map[bool]Report{}
	for _, r := range reports {
		if byTask[r.Task] == nil {
			byTask[r.Task] = map[bool]Report{}
		}
		byTask[r.Task][r.Memory] = r
	}
	for _, task := range Tasks() {
		off, on := byTask[task.Name][false], byTask[task.Name][true]
		if byTask[task.Name][false].Task == "" || byTask[task.Name][true].Task == "" {
			t.Fatalf("task %q is missing an arm from the report", task.Name)
		}
		if off.Success != off.Runs {
			t.Errorf("%s: the no-memory arm failed %d/%d; the benchmark is not measuring recall, it is measuring a task the agent cannot do",
				task.Name, off.Runs-off.Success, off.Runs)
		}
		if on.Success != on.Runs {
			t.Errorf("%s: the memory arm failed %d/%d; a strategy must never make the agent worse off",
				task.Name, on.Runs-on.Success, on.Runs)
		}
		if on.Mean >= off.Mean {
			t.Errorf("%s: the strategy costs calls (off %.2f, on %.2f)", task.Name, off.Mean, on.Mean)
		}
		if on.StrategyUsed == 0 {
			t.Errorf("%s: no strategy was ever used although it was offered %d times", task.Name, on.StrategyOffered)
		}
		if on.StrategyOffered == 0 {
			t.Errorf("%s: the pull never offered a strategy, so the arm measured nothing", task.Name)
		}
	}

	// The no-memory costs are a property of the fixture, not of the recall, and
	// they are asserted exactly: a change here means the fixture changed, and
	// every number in the trend moved with it.
	want := map[string]float64{
		"read the subject of a named message": 6,
		"mark a named message as read":        7,
		"open a message and read its body":    9,
		"find the Snooze control":             5,
	}
	for task, cost := range want {
		if got := byTask[task][false].Mean; got != cost {
			t.Errorf("%s: no-memory cost is %.2f, want %.2f — the fixture changed", task, got, cost)
		}
	}
}

func TestTheStoreLearnsAReusableStrategy(t *testing.T) {
	// The point of the whole rewrite: a read strategy that survives the
	// attempt that produced it and comes back out of a pull.
	dir := t.TempDir()
	if _, err := RunAll(dir, 4); err != nil {
		t.Fatal(err)
	}
	site := NewFixture()
	res := pullAfter(t, dir, site.Host, site.URL())
	if len(res.Strategies) == 0 {
		t.Fatal("the pull answered with no strategy; the learning path never ran")
	}
	if !res.Matched {
		t.Error("the pull named a url and did not report the page as matched")
	}
	var found bool
	for _, st := range res.Strategies {
		if st.Purpose != purposeMessageList {
			continue
		}
		found = true
		if st.Selector == "" {
			t.Error("the strategy has no selector; there is nothing to act on")
		}
		if strings.HasPrefix(st.Selector, "@") {
			t.Errorf("the strategy is a ref (%q); the store refuses refs, so this could not have come out of the admission rules", st.Selector)
		}
		if strings.Contains(st.Selector, "#") {
			t.Errorf("the strategy is an id selector (%q); the store refuses ids", st.Selector)
		}
		if st.Command != "gettext" {
			t.Errorf("the strategy's command is %q, want a read command", st.Command)
		}
		if st.Landmarks != site.Landmarks() {
			t.Errorf("the strategy carries landmarks %q, want the page's own %q", st.Landmarks, site.Landmarks())
		}
	}
	if !found {
		t.Fatalf("no strategy for %q was learned; the pull offered %+v", purposeMessageList, res.Strategies)
	}
}

func TestThePullIsScopedToThePageView(t *testing.T) {
	// A strategy belongs to one Page View (ADR-0064): the host plus the path.
	// A pull for another path on the same host must not answer with it, or a
	// strategy learned on one page would be served on every page of the site.
	dir := t.TempDir()
	if _, err := RunAll(dir, 3); err != nil {
		t.Fatal(err)
	}
	site := NewFixture()
	res := pullAfter(t, dir, site.Host, "https://"+site.Host+"/settings")
	if len(res.Strategies) != 0 {
		t.Errorf("a pull for another page view returned %d strategies; a strategy is scoped to the view it was learned under", len(res.Strategies))
	}
}

func TestControlTaskSavesLessThanTheContentTasks(t *testing.T) {
	// The bound on the claim. A pull saves rediscovery, so a task whose
	// container sits nearer the top of the page has less rediscovery to save.
	// A benchmark that only ran tasks the pull wins would have hidden that.
	results, err := RunAll(t.TempDir(), 6)
	if err != nil {
		t.Fatal(err)
	}
	saved := map[string]float64{}
	for _, r := range Summarize(results) {
		if r.Memory {
			continue
		}
		saved[r.Task] = r.Mean
	}
	control := 0.0
	for _, r := range Summarize(results) {
		if !r.Memory {
			continue
		}
		got := saved[r.Task] - r.Mean
		if r.Task == "find the Snooze control" {
			control = got
			continue
		}
		if got <= control {
			t.Errorf("%s: saved %.2f calls/run, the control task saved %.2f; the content tasks must show the larger saving", r.Task, got, control)
		}
	}
}

func TestStaleStrategyIsOfferedAndRetired(t *testing.T) {
	// The redesign case, and it is the one a v1-only run cannot see: the store
	// keeps answering with the strategy it learned from the old page, the
	// agent tries it, the read fails, and the invalid feedback retires it so
	// the pull stops offering it.
	dir := t.TempDir()
	results, err := RunPhases(dir, Options{Reps: 9, Phases: Phases(3, 3, 3)})
	if err != nil {
		t.Fatal(err)
	}
	reports := SummarizeByPhase(results)
	if len(reports) == 0 {
		t.Fatal("the phased run produced no reports")
	}
	type row struct {
		phase string
		task  string
		mem   bool
	}
	byRow := map[row]Report{}
	phases := []string{}
	for _, r := range reports {
		k := row{r.Phase, r.Task, r.Memory}
		if _, seen := byRow[k]; !seen {
			phases = append(phases, r.Phase)
		}
		byRow[k] = r
	}
	const task = "read the subject of a named message"
	stale, ok := byRow[row{"v1 strategy, site redesigned", task, true}]
	if !ok {
		t.Fatalf("the stale phase has no memory row for %q; the report has %v", task, phases)
	}
	if stale.StrategyOffered == 0 {
		t.Error("the redesign phase offered no strategy at all; the stale case is not being exercised")
	}
	// The recovery phase is where the cost falls again: by then the agent has
	// learned the redesigned page and the pull answers with a strategy that
	// fits it.
	recover, ok := byRow[row{"strategy rebuilt on v2", task, true}]
	if !ok {
		t.Fatalf("the recovery phase has no memory row for %q", task)
	}
	off, ok := byRow[row{"trained on v1", task, false}]
	if !ok {
		t.Fatal("the trained phase has no no-memory row")
	}
	if recover.Mean >= off.Mean {
		t.Errorf("the recovery phase costs %.2f against the no-memory arm's %.2f; the agent did not recover",
			recover.Mean, off.Mean)
	}
	if recover.StrategyUsed == 0 {
		t.Error("the recovery phase used no strategy; the re-learned strategy never came back")
	}
}

func TestScoreChargesFailure(t *testing.T) {
	// A failed attempt must not look cheaper than a successful one that cost
	// the same, or giving up early becomes the cheap option.
	ok := Result{Success: true, Calls: 5}
	bad := Result{Success: false, Calls: 5}
	if bad.Score() <= ok.Score() {
		t.Errorf("a failed attempt scored %d and a successful one %d; the penalty is missing", bad.Score(), ok.Score())
	}
	if want := 5 + Budget; bad.Score() != want {
		t.Errorf("failed score is %d, want %d", bad.Score(), want)
	}
}

func TestPercentileIsNearestRank(t *testing.T) {
	sorted := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if got := percentile(sorted, 50); got != 5 {
		t.Errorf("p50 is %d, want 5", got)
	}
	if got := percentile(sorted, 90); got != 9 {
		t.Errorf("p90 is %d, want 9", got)
	}
	if got := percentile(nil, 90); got != 0 {
		t.Errorf("p90 of nothing is %d, want 0", got)
	}
}

func TestWriteJSONLAppendsAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "trend.jsonl")
	results, err := RunAll(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	if werr := WriteJSONL(path, results); werr != nil {
		t.Fatal(werr)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// A second run appends rather than truncating: a trend that overwrites
	// itself is not a trend.
	if werr := WriteJSONL(path, results); werr != nil {
		t.Fatal(werr)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size()*2 {
		t.Errorf("second write produced %d bytes, want %d", after.Size(), before.Size()*2)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	lines := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatalf("line %d is not JSON: %v", lines, err)
		}
		if _, ok := rec["cost"]; !ok {
			t.Errorf("line %d has no cost field", lines)
		}
		if _, ok := rec["task"]; !ok {
			t.Errorf("line %d has no task field", lines)
		}
		if _, ok := rec["strategyOffered"]; !ok {
			t.Errorf("line %d has no strategyOffered field", lines)
		}
		if _, ok := rec["strategyUsed"]; !ok {
			t.Errorf("line %d has no strategyUsed field", lines)
		}
		lines++
	}
	if lines != len(results)*2 {
		t.Errorf("read %d lines, want %d", lines, len(results)*2)
	}
}

func TestRunRejectsNonsense(t *testing.T) {
	if _, err := RunAll(t.TempDir(), 0); err == nil {
		t.Error("zero repetitions was accepted")
	}
	if _, err := RunPhases(t.TempDir(), Options{Reps: 2, Phases: Phases(3, 3, 3)}); err == nil {
		t.Error("fewer repetitions than phases was accepted; the phases would be silently uneven")
	}
	if _, err := RunPhases(t.TempDir(), Options{Reps: 9}); err == nil {
		t.Error("a run with no phases was accepted")
	}
}

func TestFormatTableMentionsEveryTask(t *testing.T) {
	results, err := RunAll(t.TempDir(), 4)
	if err != nil {
		t.Fatal(err)
	}
	table := FormatTable(Summarize(results))
	for _, task := range Tasks() {
		if !strings.Contains(table, task.Name) {
			t.Errorf("the report omits %q", task.Name)
		}
	}
	if !strings.Contains(table, "STRATEGIES") {
		t.Errorf("the table has no strategy column:\n%s", table)
	}
	trend := FormatTrend(SummarizeByPhase(results))
	if !strings.Contains(trend, "SAVED") {
		t.Errorf("the trend table has no savings column:\n%s", trend)
	}
}

func TestTheLandingPointsAtThePull(t *testing.T) {
	// ADR-0064's landing contract: a landing carries a pointer to the pull and
	// never the strategies themselves. A landing that handed the strategies
	// over would be handing a claim about the site over inside a result the
	// agent was about to trust as an observation.
	dir := t.TempDir()
	if _, err := RunAll(dir, 4); err != nil {
		t.Fatal(err)
	}
	m, err := memory.New(memory.Options{DataDir: dir, BrowserID: "bench"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	site := NewFixture()
	sess := &Session{Site: site, TabID: 42, Memory: store{m}}
	sess.call("navigate")
	if sess.pointer == nil {
		t.Fatal("the landing advertised nothing although the host has learned strategies")
	}
	if sess.pointer.Host != site.Host {
		t.Errorf("the pointer names %q, want %q", sess.pointer.Host, site.Host)
	}
	if sess.pointer.Strategies == 0 {
		t.Error("the pointer counts no strategies although the pull has some")
	}
	if sess.pointer.Pull == "" {
		t.Error("the pointer does not say how to pull")
	}
	// And the pull the agent makes is for the page view the fixture is on.
	if _, ok := sess.useStrategy(goal{Kind: wantRead, Subject: "Quarterly report", Purpose: purposeMessageList}); !ok {
		t.Error("the pull did not answer the goal although the host has a strategy for it")
	}
	if !sess.pulled.Matched {
		t.Error("the pull named a url and did not report the page as matched")
	}
	if sess.pulled.View != "/" {
		t.Errorf("the pull answered for view %q, want the fixture's own path", sess.pulled.View)
	}
}

// pullAfter opens the store a run left behind and asks it what it knows.
//
// It goes through the manager's own pull rather than reading the card file,
// because the pull is the path an agent takes: what is asserted here is
// exactly what an agent would have been handed.
func pullAfter(t *testing.T, dir, host, url string) memory.PullResult {
	t.Helper()
	m, err := memory.New(memory.Options{DataDir: dir, BrowserID: "bench"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	res, err := m.Pull(host, url)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// A strategy that resolves to the wrong container is filed as invalid, not as
// a success.
//
// The distinction is the whole point of the recall path: a selector that
// resolves proves nothing about whether it answered the question. Filing it
// as a success verifies the strategy, so a wrong one is promoted instead of
// demoted — and the benchmark, whose job is to measure what the store does
// with a stale strategy, would be measuring its own corruption.
func TestAStrategyThatDoesNotAnswerIsFiledAsInvalid(t *testing.T) {
	dir := t.TempDir()
	m, err := memory.New(memory.Options{DataDir: dir, BrowserID: "bench"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()

	site := NewFixture()
	// [role=list] resolves — to the folder list, not the message list. The
	// fixture says so itself (TestARoleSelectorFindsTheWrongContainer).
	if ok, text := site.Resolve("[role=list]"); !ok || strings.Contains(text, "Quarterly report") {
		t.Fatalf("the fixture no longer answers [role=list] with the wrong container: ok=%v", ok)
	}
	_, path, ok := memory.ViewKey(site.URL())
	if !ok {
		t.Fatalf("the fixture's url does not name a page view: %s", site.URL())
	}
	st, err := memory.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	card := &memory.SiteCard{
		Host:        site.Host,
		Revision:    1,
		UpdatedAtMs: 1_700_000_000_000,
		Identity:    memory.ViewIdentity,
		Knowledge: []memory.KnowledgeEntry{{
			ID: "k_wrong", Version: 1, Purpose: purposeMessageList, Status: memory.KnowledgeVerified,
			Applicability: memory.KnowledgeScope{Page: memory.ViewDigest(site.Host, path), Landmarks: site.Landmarks()},
			Strategy:      memory.ReadStrategy{Command: "gettext", Params: memory.ReadParams{Selector: "[role=list]"}},
		}},
	}
	if putErr := st.Put(card); putErr != nil {
		t.Fatal(putErr)
	}

	sess := &Session{
		Site:   site,
		Memory: store{m},
		TabID:  1,
		Record: func(command, target string, ok bool, text string) {},
	}
	if _, ok := sess.useStrategy(goal{Kind: wantRead, Subject: "Quarterly report", Purpose: purposeMessageList}); ok {
		t.Fatal("the strategy answered the goal although its container is the wrong one")
	}
	if sess.strategyUsed {
		t.Error("a strategy that did not answer was counted as used")
	}

	after, err := st.Read(site.Host)
	if err != nil || after == nil {
		t.Fatalf("the store did not answer after the attempt: %v", err)
	}
	var checked bool
	for _, k := range after.Knowledge {
		if k.ID != "k_wrong" {
			continue
		}
		checked = true
		if k.Status == memory.KnowledgeVerified {
			t.Errorf("the strategy is still verified after a read that did not answer: %+v", k)
		}
		if k.Evidence.Successes != 0 {
			t.Errorf("the strategy recorded %d successes for a read that did not answer", k.Evidence.Successes)
		}
		if k.Evidence.Failures == 0 {
			t.Errorf("the strategy recorded no failure for a read that did not answer: %+v", k)
		}
	}
	if !checked {
		t.Fatalf("the strategy is gone from the card; the attempt was never filed against it: %+v", after.Knowledge)
	}
}
