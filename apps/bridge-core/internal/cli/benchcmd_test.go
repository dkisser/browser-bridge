// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

//go:build bench

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"browser-bridge/internal/core"
	"browser-bridge/internal/memory"
	"browser-bridge/internal/memory/bench"
)

// The bench CLI has one job beyond producing numbers: it must not be able to
// damage the store it is measuring. Its own store is a throwaway directory, so
// a bug here writes to a temp dir rather than to the strategies the daemon has
// learned from real browsing. That property is asserted rather than assumed.

func withBenchHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("BB_HOME", dir)
	return dir
}

func TestBenchRunIsSelfContained(t *testing.T) {
	home := withBenchHome(t)

	stdout, stderr, err := runCLI(t, "memory", "bench", "run", "--train", "2", "--stale", "1", "--rebuild", "2")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	for _, want := range []string{
		"strategy saves", "By phase", "trained on v1", "v1 strategy, site redesigned", "strategy rebuilt on v2",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the report does not mention %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "strategy COSTS") {
		t.Errorf("the strategy came out worse than no strategy somewhere, which the design says is impossible:\n%s", stdout)
	}

	// The run must have written only its log under the data dir. If it had
	// written a strategy, the fixture's host would be sitting in the real store
	// and would be handed to a real agent's next visit to a made-up domain.
	entries, err := os.ReadDir(filepath.Join(home, "data"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			t.Errorf("the bench created %s under the data dir; it is meant to work in a throwaway store", e.Name())
		}
		if e.Name() != benchLogName {
			t.Errorf("the bench created %s under the data dir; only the log belongs there", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(home, "data", benchLogName)); err != nil {
		t.Errorf("the bench log was not written: %v", err)
	}
}

func TestBenchRunAppendsAcrossInvocations(t *testing.T) {
	withBenchHome(t)
	first, _, err := runCLI(t, "memory", "bench", "run", "--train", "2", "--stale", "0", "--rebuild", "0")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := runCLI(t, "memory", "bench", "run", "--train", "2", "--stale", "0", "--rebuild", "0")
	if err != nil {
		t.Fatal(err)
	}
	// Same repetitions must give the same numbers, or a trend drawn across two
	// invocations is comparing two different experiments.
	if !strings.Contains(first, "strategy saves") || !strings.Contains(second, "strategy saves") {
		t.Errorf("a single-phase run reported no saving:\n%s\n---\n%s", first, second)
	}

	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	recs, err := readJSONL(filepath.Join(env.DataDir(), benchLogName))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 32 { // 2 reps x 4 tasks x 2 arms, twice
		t.Errorf("the log holds %d records, want 32; it is not accumulating across runs", len(recs))
	}
	for _, r := range recs {
		if r["mode"] != "fixture" {
			t.Errorf("record has mode %v, want fixture", r["mode"])
		}
	}
}

func TestBenchRunRejectsEmptySchedule(t *testing.T) {
	withBenchHome(t)
	_, _, err := runCLI(t, "memory", "bench", "run", "--train", "0", "--stale", "0", "--rebuild", "0")
	if err == nil {
		t.Error("a run with no repetitions was accepted")
	}
}

func TestBenchReportOnAnEmptyLog(t *testing.T) {
	withBenchHome(t)
	stdout, _, err := runCLI(t, "memory", "bench", "report")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "Nothing recorded yet") {
		t.Errorf("an empty log did not say so:\n%s", stdout)
	}
	if !strings.Contains(stdout, "bench record") {
		t.Errorf("an empty log did not say what to do next:\n%s", stdout)
	}
}

func TestBenchRecordDerivesCountsFromTheTrace(t *testing.T) {
	// The point of the live half: the call count comes out of the recorded
	// trace, not out of a human counting. So the test plants a trace and checks
	// the numbers that come back.
	withBenchHome(t)
	seedTrace(t, 5, 2)
	seedStrategyOffered(t, 2)

	stdout, _, err := runCLI(t, "memory", "bench", "record",
		"--host", "news.example.com", "--task", "find the top story",
		"--ok", "--strategy", "used", "--since", "1h", "--calls", "8", "--failures", "2")
	if err != nil {
		t.Fatal(err)
	}
	// Eight, not five: the navigate is a call too, and the two the browser
	// rejected are calls too. The fixture half counts them the same way
	// (bench.Score) and the two write one column, so counting only what was
	// accepted here made a wasted call free on one side of the ledger and
	// expensive on the other.
	if !strings.Contains(stdout, "8 call(s), 2 rejected") {
		t.Errorf("the trace counts were not read back:\n%s", stdout)
	}
	if strings.Contains(stdout, "!") {
		t.Errorf("a self-consistent report was flagged as a disagreement:\n%s", stdout)
	}

	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	recs, err := readJSONL(filepath.Join(env.DataDir(), benchLogName))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1", len(recs))
	}
	rec := recs[0]
	if rec["mode"] != "live" {
		t.Errorf("mode is %v, want live", rec["mode"])
	}
	if got := rec["calls"]; got != float64(8) {
		t.Errorf("calls is %v, want 8", got)
	}
	if got := rec["strategiesOffered"]; got != float64(2) {
		t.Errorf("strategiesOffered is %v, want 2; the number of strategies offered has to come from the trace, not from the agent", got)
	}
	if rec["strategyOffered"] != true {
		t.Errorf("strategyOffered is %v, want true", rec["strategyOffered"])
	}
	if _, ok := rec["cardLines"]; ok {
		t.Error("the record still carries an entry count; no record does any more")
	}
	if got := rec["failures"]; got != float64(2) {
		t.Errorf("failures is %v, want 2", got)
	}
	if rec["strategyUsed"] != true {
		t.Errorf("strategyUsed is %v, want true", rec["strategyUsed"])
	}
	if rec["crossCheck"] != true {
		t.Errorf("crossCheck is %v, want true", rec["crossCheck"])
	}
}

func TestBenchRecordFlagsADisagreement(t *testing.T) {
	// A window that covers the wrong stretch of session is the most common way
	// a hand-rolled baseline becomes quietly wrong, so the mismatch has to be
	// recorded on the row and not just printed.
	withBenchHome(t)
	seedTrace(t, 5, 2)
	seedStrategyOffered(t, 1)

	stdout, _, err := runCLI(t, "memory", "bench", "record",
		"--host", "news.example.com", "--task", "find the top story",
		"--ok", "--strategy", "used", "--since", "1h", "--calls", "9")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "you reported 9 calls, the trace shows 8") {
		t.Errorf("the disagreement was not reported:\n%s", stdout)
	}

	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	recs, err := readJSONL(filepath.Join(env.DataDir(), benchLogName))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0]["crossCheck"] != false {
		t.Errorf("the disagreement was not recorded on the row: %+v", recs)
	}
	if _, ok := recs[0]["mismatches"]; !ok {
		t.Error("the record does not carry the mismatches")
	}
}

func TestBenchRecordRejectsNonsense(t *testing.T) {
	withBenchHome(t)
	cases := [][]string{
		{"memory", "bench", "record", "--ok"},                               // no task
		{"memory", "bench", "record", "--task", "t", "--strategy", "maybe"}, // bad strategy value
		{"memory", "bench", "record", "--task", "t", "--since", "0s"},       // empty window
	}
	for _, args := range cases {
		if _, _, err := runCLI(t, args...); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestBenchReportSeparatesArms(t *testing.T) {
	withBenchHome(t)
	if _, _, err := runCLI(t, "memory", "bench", "run", "--train", "2", "--stale", "0", "--rebuild", "0"); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCLI(t, "memory", "bench", "report", "--mode", "live")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "No records matched") {
		t.Errorf("--mode live should report that nothing matched, since only fixture runs exist:\n%s", stdout)
	}
	stdout, _, err = runCLI(t, "memory", "bench", "report", "--mode", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "strategy offered") {
		t.Errorf("the report does not say how often a strategy was offered, which is the number that distinguishes 'not helping' from 'never offered':\n%s", stdout)
	}
	if !strings.Contains(stdout, "no strategy") || !strings.Contains(stdout, "strategy  ") {
		t.Errorf("the report does not separate the two arms:\n%s", stdout)
	}
}

func TestBenchJSONLRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "log.jsonl")
	for i := 0; i < 3; i++ {
		if err := appendJSONL(path, map[string]any{"i": i}); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := readJSONL(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("read %d records, want 3", len(recs))
	}
	if recs[2]["i"] != float64(2) {
		t.Errorf("the last record is %v, want i=2", recs[2]["i"])
	}
	// A missing log is not an error; a first run has nothing to report.
	recs, err = readJSONL(filepath.Join(t.TempDir(), "absent.jsonl"))
	if err != nil || len(recs) != 0 {
		t.Errorf("a missing log gave %v / %v, want no error and no records", recs, err)
	}
}

// seedStrategyOffered plants the records that now mean "a strategy was handed
// over": a pull that returned a read strategy. It is what makes "was a strategy
// offered" a derived fact rather than something the report has to take on
// trust.
func seedStrategyOffered(t *testing.T, times int) {
	t.Helper()
	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	m, err := memory.New(memory.Options{DataDir: env.DataDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()
	// Written straight into the stream rather than through a Manager hook.
	// KindRecommendation is part of the stream's closed record set, so a
	// consumer writing one is not reaching into a private — it is using the
	// same contract the daemon writes it through. It carries the meaning
	// KindCardShown used to carry: a read strategy reached an agent.
	host := "news.example.com"
	for i := 0; i < times; i++ {
		if err := m.Stream().Append(memory.TraceRecord{
			Kind:    memory.KindRecommendation,
			AtMs:    time.Now().UnixMilli(),
			Host:    host,
			TabID:   1,
			Browser: "bench",
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// seedTrace writes okCalls successful and errCalls rejected calls for one host,
// through the real Manager, so the record path reads the same stream the daemon
// would have written.
func seedTrace(t *testing.T, okCalls, errCalls int) {
	t.Helper()
	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	m, err := memory.New(memory.Options{DataDir: env.DataDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Close() }()

	host := "news.example.com"
	m.RecordCommand("env-0", "navigate", host, 1, map[string]any{"url": "https://" + host + "/"})
	m.RecordResult("env-0", "navigate", host, 1, core.ResponsePayload{Status: "ok", Data: json.RawMessage(`{"url":"https://` + host + `/"}`)})
	n := 1
	for i := 0; i < okCalls; i++ {
		envID := fmt.Sprintf("env-ok-%d", n)
		n++
		m.RecordCommand(envID, "gettext", host, 1, map[string]any{"selector": "@e1"})
		m.RecordResult(envID, "gettext", host, 1, core.ResponsePayload{
			Status: "ok", Data: json.RawMessage(`{"text":"headline"}`)})
	}
	for i := 0; i < errCalls; i++ {
		envID := fmt.Sprintf("env-err-%d", n)
		n++
		m.RecordCommand(envID, "gettext", host, 1, map[string]any{"selector": "div.nope"})
		m.RecordResult(envID, "gettext", host, 1, core.ResponsePayload{
			Status: "error", Error: "element_not_found", Message: "no match"})
	}
}

// The regression this test exists for: an agent was offered a strategy, ignored
// it, and had every call rejected. That is the worst outcome the live half can
// record, and it used to record cost 0 — the best possible number — because
// only accepted calls counted, and then be dropped from the trend entirely as a
// mis-windowed run. The operator was told to widen --since, which is the wrong
// remedy for a real regression.
func TestBenchRecordKeepsTheAllRejectedRun(t *testing.T) {
	withBenchHome(t)
	seedTrace(t, 0, 4)
	seedStrategyOffered(t, 1)

	stdout, _, err := runCLI(t, "memory", "bench", "record",
		"--host", "news.example.com", "--task", "find the top story",
		"--ok=false", "--strategy", "ignored", "--since", "1h")
	if err != nil {
		t.Fatal(err)
	}
	// Five, not four: seedTrace always writes a navigate, which was accepted.
	// The four rejections are on top of it, and they are calls too.
	if !strings.Contains(stdout, "5 call(s), 4 rejected") {
		t.Errorf("the rejected calls were not counted as calls:\n%s", stdout)
	}
	// No banner: nothing disagreed, the agent simply did badly.
	if strings.Contains(stdout, "!") {
		t.Errorf("a self-consistent report was flagged as a disagreement:\n%s", stdout)
	}

	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	recs, err := readJSONL(filepath.Join(env.DataDir(), benchLogName))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1", len(recs))
	}
	rec := recs[0]
	if got := rec["calls"]; got != float64(5) {
		t.Errorf("calls is %v, want 5", got)
	}
	if got := rec["failures"]; got != float64(4) {
		t.Errorf("failures is %v, want 4", got)
	}
	// The fixture half charges the budget on top of the calls when the attempt
	// failed (bench.Score). This one has to charge it too, or the two write
	// different units into the same averaged column.
	want := float64(5 + bench.Budget)
	if got := rec["cost"]; got != want {
		t.Errorf("cost is %v, want %v", got, want)
	}

	// And it must survive into the trend rather than being reported as a
	// mis-windowed run.
	report, _, err := runCLI(t, "memory", "bench", "report", "--mode", "live")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report, "runs 1") {
		t.Errorf("the run was left out of its own trend:\n%s", report)
	}
	if strings.Contains(report, "left out") {
		t.Errorf("the run was skipped as a mis-windowed record:\n%s", report)
	}
}

// The two halves of this command are two different experiments. The first
// version of the report grouped on (task, arm) and averaged a fixture run into a
// live one, producing a number that described neither — a script on a synthetic
// page and an agent on a real site are not two samples of the same thing.
func TestBenchReportNeverAveragesAcrossModes(t *testing.T) {
	withBenchHome(t)
	if _, _, err := runCLI(t, "memory", "bench", "run", "--train", "2", "--stale", "0", "--rebuild", "0"); err != nil {
		t.Fatal(err)
	}
	// A live record for one of the same task names, with a cost the fixture run
	// would never produce.
	appendLive(t, "read the subject of a named message", true, 17)

	stdout, _, err := runCLI(t, "memory", "bench", "report")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(stdout, "\n")
	var fixtureRow, liveRow string
	for _, l := range lines {
		if !strings.Contains(l, "read the subject of a named message") {
			continue
		}
		switch {
		case strings.HasPrefix(l, "fixture"):
			fixtureRow = l
		case strings.HasPrefix(l, "live"):
			liveRow = l
		}
	}
	if fixtureRow == "" || liveRow == "" {
		t.Fatalf("the two modes did not get their own rows:\n%s", stdout)
	}
	if strings.Contains(fixtureRow, "17.00") || strings.Contains(liveRow, "3.00") {
		t.Errorf("a fixture result and a live result were averaged together:\nfixture: %s\nlive:     %s",
			fixtureRow, liveRow)
	}
	if !strings.Contains(liveRow, "17.00") {
		t.Errorf("the live row lost its own number: %s", liveRow)
	}
}

// A live record whose window caught no calls is not a measurement of the task —
// it is a measurement of the wrong stretch of session. It must not drag a real
// mean toward zero.
func TestBenchReportExcludesEmptyWindows(t *testing.T) {
	withBenchHome(t)
	appendLive(t, "find the top story", true, 9)
	appendLive(t, "find the top story", true, 0) // window missed the task

	stdout, _, err := runCLI(t, "memory", "bench", "report", "--mode", "live")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "mean calls   9.00") {
		t.Errorf("the empty window was averaged in:\n%s", stdout)
	}
	if !strings.Contains(stdout, "left out") {
		t.Errorf("the excluded record was not accounted for:\n%s", stdout)
	}
	if !strings.Contains(stdout, "1 live record(s) left out") {
		t.Errorf("the excluded record was not counted:\n%s", stdout)
	}
}

func appendLive(t *testing.T, task string, strategyUsed bool, calls int) {
	t.Helper()
	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	rec := map[string]any{
		"at": time.Now().UnixMilli(), "mode": "live", "task": task,
		"ok": true, "memory": strategyUsed, "strategyOffered": strategyUsed, "strategyUsed": strategyUsed,
		"calls": calls, "failures": 0, "cost": calls, "crossCheck": calls > 0,
	}
	if calls == 0 {
		rec["mismatches"] = []any{"you said no strategy was offered but the trace window contains a pull that handed one over"}
	}
	if err := appendJSONL(filepath.Join(env.DataDir(), benchLogName), rec); err != nil {
		t.Fatal(err)
	}
}

// The arm a run belongs to comes from --strategy, and the "was a strategy
// offered" column comes from the trace. When the flag is optional those two
// disagree in the worst way: the run lands in the no-strategy arm while the same
// row reports a strategy was handed over, and crossCheck says true.
func TestBenchRecordRefusesAnUnstatedArm(t *testing.T) {
	withBenchHome(t)
	seedTrace(t, 2, 0)
	seedStrategyOffered(t, 1)

	_, _, err := runCLI(t, "memory", "bench", "record",
		"--host", "news.example.com", "--task", "find the top story", "--ok")
	if err == nil {
		t.Fatal("a run with no --strategy was accepted and filed under an arm nobody chose")
	}
	if !strings.Contains(err.Error(), "--strategy is required") {
		t.Errorf("err = %v, want it to say what is missing", err)
	}

	// Nothing was written.
	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	if recs, readErr := readJSONL(filepath.Join(env.DataDir(), benchLogName)); readErr == nil && len(recs) != 0 {
		t.Errorf("a rejected run still wrote %d record(s)", len(recs))
	}
}

// bench.jsonl is documented as the artifact a trend can be recomputed from, so
// a row describing a window that caught nothing is worse than no row: it says
// an agent made zero calls and everything cross-checked.
func TestBenchRecordRefusesAWindowThatCaughtNothing(t *testing.T) {
	withBenchHome(t)
	seedTrace(t, 2, 0)

	// A host the trace never mentions.
	stdout, _, err := runCLI(t, "memory", "bench", "record",
		"--host", "wrong.example", "--task", "find the top story",
		"--ok", "--strategy", "none", "--since", "1h")
	if err != nil {
		t.Fatalf("a mistyped host is not a crash: %v", err)
	}
	if !strings.Contains(stdout, "No calls in the last") {
		t.Errorf("the run was recorded instead of refused:\\n%s", stdout)
	}

	env, err := EnvFromOSEnv()
	if err != nil {
		t.Fatal(err)
	}
	if recs, readErr := readJSONL(filepath.Join(env.DataDir(), benchLogName)); readErr == nil && len(recs) != 0 {
		t.Errorf("an empty window still wrote %d record(s): %v", len(recs), recs)
	}

	// A URL is normalised rather than rejected — it names the same host and a
	// person typing one has answered the question they meant to ask. What has to
	// be refused is something that names no site at all.
	stdout, _, err = runCLI(t, "memory", "bench", "record",
		"--host", "https://news.example.com/", "--task", "find the top story",
		"--ok", "--strategy", "none", "--since", "1h")
	if err != nil {
		t.Fatalf("a URL host was refused: %v", err)
	}
	if !strings.Contains(stdout, "1 call(s)") && !strings.Contains(stdout, "3 call(s)") {
		t.Errorf("a normalised URL host did not match the trace:\n%s", stdout)
	}
	if _, _, err := runCLI(t, "memory", "bench", "record",
		"--host", "not a host", "--task", "t", "--ok", "--strategy", "none", "--since", "1h"); err == nil {
		t.Error("a string naming no site was accepted as a host")
	}
}
