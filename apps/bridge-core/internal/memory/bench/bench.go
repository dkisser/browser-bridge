// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

// Package bench measures whether the self-learning store actually changes what
// an agent does on a site it has already used.
//
// It exists because "the knowledge is offered" and "the knowledge helps" are
// different claims, and only the second one is worth anything. The harness is
// deliberately deterministic: the same run produces the same numbers, so a
// change in the trend is a change in the mechanism rather than in the weather.
//
// What this measures, precisely: whether the pull path hands back information
// a *disciplined* consumer can act on. The scripted agent here already follows
// the protocol ADR-0003 sets out — snapshot before reading, address elements by
// the refs or the classes that snapshot hands out — so the credit the store can
// earn is not the protocol discipline, which the agent has either way; it is the
// site-specific part, namely which of a page's several addressable containers
// is the one worth reading. Without a strategy that knowledge has to be
// rediscovered on every attempt; with one it is handed over.
//
// The pull is the only path (ADR-0064). A snapshot returns observation and
// nothing else, so the agent has to ask the store for what it knows, and the
// store has to be told what happened afterwards: a read that answered its goal
// is filed back as a success, and a strategy that has gone stale is filed back
// as an invalid. Nothing is learned by watching.
//
// It does NOT measure an LLM's behaviour, and the numbers here must not be
// quoted as if they did. An LLM-driven run against a real site is a different
// harness — it has to supply a driver, a live browser and a real account — and
// its result is the one that answers "does this help an agent". This one
// answers three narrower questions, and all three are worth having:
//
//  1. Does the read → learn → pull plumbing work end to end on a page built to
//     be ambiguous?
//  2. By how much is there to win, and on which tasks? The Snooze row is the
//     control case: its container is nearer the top of the page, so it has less
//     rediscovery to save.
//  3. What happens when the site is redesigned underneath a strategy that was
//     learned from the old one. That is the risk, and it is the one a v1-only
//     run cannot see.
package bench

import (
	"fmt"
	"sort"
	"strings"

	"browser-bridge/internal/core"
	"browser-bridge/internal/memory"
)

// Memory is the store's side of the harness.
//
// It is the daemon's own API, narrowed to what an agent does with it: pull the
// strategies for a page view, bind a recall to the command that will execute
// it, finish a read so an operation id exists, and file the outcome against
// that operation id. A Session without one is the arm that does not use
// memory: it neither pulls nor learns.
type Memory interface {
	// Pull asks the store what it knows about a page view.
	Pull(host, url string) (memory.PullResult, error)
	// Bind resolves a recall id into the command that will carry it out.
	Bind(cmd *core.CommandPayload) error
	// Finish records a read and issues the operation id its outcome is
	// filed against.
	Finish(cmd core.CommandPayload, obs core.Observation, p core.ResponsePayload) *core.LearningInfo
	// Feedback files an outcome against an operation id.
	Feedback(cmd core.CommandPayload) (any, error)
	// Pointer is what a landing carries: the host has learned something and
	// here is how to pull it.
	Pointer(command, host string, tabID int) *core.MemoryPointer
}

// Task is one thing the agent is asked to do. The name is stable so results
// can be compared across runs.
type Task struct {
	Name string
	// Run performs the task against the site using the given session, and
	// returns whether it succeeded. A session is one attempt with its own
	// fresh budget, so a task that fails does not poison the next repetition.
	Run func(s *Session) bool
}

// Call records one thing the agent did, and whether the browser accepted it.
type Call struct {
	Op     string
	Target string
	OK     bool
}

// Session is one attempt at a task: the scripted agent, the site it is driving,
// and the counters. It is wired to the real memory Manager, so the pull, the
// learning and the recall all run exactly as they do in the daemon — only the
// browser is replaced.
type Session struct {
	Site *Site
	// Memory is the store, or nil for the arm that does not use it.
	Memory Memory
	// Record reports an attempted call so the runner can put it in the trace.
	Record func(command, target string, ok bool, text string)
	// TabID is the tab this attempt drives. It is per-attempt because the two
	// arms must not share one: a tab's state is keyed by id, so sharing it
	// means the memory arm's landing reads the no-memory arm's page as the
	// digest it is checked against. Zero means 1, which is what the
	// single-attempt tests want and is never a collision because they build
	// one session at a time.
	TabID int

	calls    []Call
	failures int
	taken    int
	// pending is the snapshot text the protocol already paid for, kept so the
	// scripted agent reads the same rendering the store parsed.
	pending string
	// pointer is what the landing advertised, when the landing carried one.
	pointer *core.MemoryPointer
	// pulled is the last pull's answer, kept so a test can assert what the
	// store offered without pulling again.
	pulled memory.PullResult
	// strategyOffered records whether a pull returned a strategy at all
	// during this attempt, which is what makes "the agent had the
	// information" a checkable fact rather than an assumption.
	strategyOffered bool
	// strategyUsed records whether a strategy the pull returned is the one
	// that answered the question. It is kept apart from strategyOffered
	// because a strategy can be offered and still be useless, and a benchmark
	// that conflated the two would let a regression hide.
	strategyUsed bool
	// learned counts the outcomes the store accepted. It is the check that
	// the learning path really ran rather than merely being called.
	learned int
	// learnErr is the first refusal the store gave, kept so a failure is
	// visible instead of being swallowed.
	learnErr error
	// noteRef is the target the successful container read was addressed by.
	noteRef string
	// read is the set of targets already spent on this attempt, so the same
	// container is never charged twice.
	read map[string]bool
}

// Budget is how many calls an attempt may make before it is declared hopeless.
// A real agent does not have a hard limit, but the benchmark needs one or a
// hopeless strategy runs forever.
//
// It is enforced, in solve and findContainer, and it is also the penalty a failed
// attempt is charged in Result.Score — so the two uses cannot disagree about what
// "hopeless" means. It used to be only the penalty, with a 'taken' counter that
// nothing read: a documented cap that does not exist is worse than none, because
// the numbers still look bounded.
const Budget = 12

// exhausted reports whether this attempt has spent its budget. Every loop that
// can run more than once checks it, so a strategy that would otherwise keep
// trying stops the way a real agent's caller eventually stops it.
func (s *Session) exhausted() bool { return s.taken >= Budget }

func (s *Session) spend(op, target string, ok bool, text string) {
	s.calls = append(s.calls, Call{Op: op, Target: target, OK: ok})
	if s.Record != nil {
		s.Record(op, target, ok, text)
	}
	if !ok {
		s.failures++
	}
	s.taken++
}

// tabID is the tab this attempt drives, never zero: the store keys a page by
// its tab, and a tab of zero has no page.
func (s *Session) tabID() int {
	if s.TabID == 0 {
		return 1
	}
	return s.TabID
}

// observation is what the agent reports about the page it is on.
//
// It is synthetic, and it is honest: a document id (a fresh document per
// attempt, because every attempt is a fresh page load), a view id (the fixture
// has exactly one page view, and it is the same for both versions of the site
// because the address does not change), the page's own url, the landmark mask
// the page really has, and whether the read hit its target.
func (s *Session) observation(matched bool) core.Observation {
	return core.Observation{
		Landmarks: s.Site.Landmarks(),
		Document:  fmtID("doc", s.tabID()),
		View:      fmtID("view", 1),
		URL:       s.Site.URL(),
		Matched:   matched,
	}
}

// report tells the store what a read was, through the explicit path ADR-0064
// defines: FinishRead issues an operation id, and the operation id is what the
// outcome is filed against.
//
// The outcome is the caller's decision, because the two reads are different
// things:
//
//   - A read that answered the goal is a success — and, when its selector is
//     structural, that is what creates the candidate strategy.
//   - A recalled strategy that resolved but did not answer is an invalid: the
//     strategy is wrong or stale, and this is the only way the store hears
//     that, and the only way a stale strategy ever stops being offered.
//   - A read the browser refused is an invalid too: the element was not there.
//
// An exploratory read that succeeded but did not answer is not filed at all
// (the caller simply does not report it): the agent does not know whether the
// strategy was wrong or the goal was, and filing one "unknown" per decoy read
// would fill the trace with noise and change nothing.
//
// Filing a success for a strategy that did not answer would be worse than
// noise: it verifies the strategy, so a wrong one is promoted instead of
// demoted, and the benchmark measures the very signal it corrupts.
func (s *Session) report(cmd core.CommandPayload, selector string, found bool, text string, g goal, outcome string) {
	if s.Memory == nil {
		return
	}
	obs := s.observation(found)
	p := core.ResponsePayload{Status: "ok", Data: mustJSON(map[string]any{"text": text})}
	if !found {
		p = core.ResponsePayload{
			Status:  "error",
			Error:   "element_not_found",
			Message: "Element not found: " + selector,
		}
	}
	info := s.Memory.Finish(cmd, obs, p)
	if info == nil || info.OperationID == "" {
		return
	}
	_, err := s.Memory.Feedback(core.CommandPayload{
		Command: "memory:feedback",
		TabID:   s.tabID(),
		Params: map[string]any{
			"operationId": info.OperationID,
			"outcome":     outcome,
			"purpose":     g.Purpose,
		},
	})
	if err != nil {
		if s.learnErr == nil {
			s.learnErr = err
		}
		return
	}
	s.learned++
}

// Result is one attempt's numbers.
type Result struct {
	Task   string `json:"task"`
	Memory bool   `json:"memory"`
	// Phase names the stretch of repetitions this attempt belonged to, and
	// SiteVersion the site it ran against. Together they are what makes a
	// redesign measurable: the interesting curve is not "better over time" but
	// "good, then gone, then good again", and that shape only exists if each
	// attempt remembers which world it was in.
	Phase   string `json:"phase,omitempty"`
	Version int    `json:"siteVersion"`
	Success bool   `json:"success"`
	Calls   int    `json:"calls"`
	// Failures is how many calls the browser refused.
	Failures int `json:"failures"`
	// StrategyOffered is whether a pull returned a strategy during this
	// attempt. It is the "was the information there" half of the claim.
	StrategyOffered bool `json:"strategyOffered"`
	// StrategyUsed is whether a strategy the pull returned is the one that
	// answered the question. A strategy that was offered and did not answer
	// — the stale case — is offered and not used, and the two are kept apart
	// so that one cannot hide inside the other.
	StrategyUsed bool `json:"strategyUsed"`
}

// Score is the number the trend is drawn from: what the attempt cost.
//
// It is the call count, with a failed attempt charged the budget on top, and
// that is a deliberate change from scoring only the calls the browser rejected.
// A rejected call is obviously wasted, but a read of the *wrong* container is
// not rejected — it succeeds, returns the wrong text, and leaves the agent
// exactly where it started. Scoring only rejections made that free, both arms
// came out at zero, and the benchmark reported no difference on a page built
// specifically to have one. Calls are the unit an agent operator feels, and
// every wasted call is a call.
//
// The failure penalty is there so that giving up early is never the cheap
// option: an attempt that spends two calls and fails must not look better than
// one that spends two and succeeds.
func (r Result) Score() int {
	if r.Success {
		return r.Calls
	}
	return r.Calls + Budget
}

// Report is the aggregate over repetitions.
type Report struct {
	Task    string  `json:"task"`
	Memory  bool    `json:"memory"`
	Runs    int     `json:"runs"`
	Success int     `json:"success"`
	Mean    float64 `json:"meanCost"`
	Median  float64 `json:"medianCost"`
	Min     int     `json:"minCost"`
	Max     int     `json:"maxCost"`
	// p90 is reported because the mean alone is not a trend: a distribution
	// with one bad tail and a good median looks the same as a uniformly
	// improved one.
	P90 int `json:"p90Cost"`
	// Rejects is the mean number of calls the browser refused. It is reported
	// next to the cost rather than folded into it because it is the part a
	// stale strategy is responsible for: a cost improvement with no movement
	// here says the pull did the work and the invalid feedback did not.
	Rejects float64 `json:"meanRejects"`
	// StrategyOffered is how many of the runs were given a strategy at all. A
	// regression that silently stops answering pulls shows up here as a drop,
	// which is a different failure from "the strategy stopped helping".
	StrategyOffered int `json:"strategyOffered"`
	StrategyUsed    int `json:"strategyUsed"`
	// Phase is carried through from the results so a trend table can be built
	// without re-joining against the raw run.
	Phase string `json:"phase,omitempty"`
}

func summarize(task string, memory bool, results []Result) Report {
	rep := Report{Task: task, Memory: memory, Runs: len(results), Phase: results[0].Phase}
	scores := make([]int, 0, len(results))
	rejects := 0
	for _, r := range results {
		if r.Success {
			rep.Success++
		}
		rejects += r.Failures
		rep.StrategyOffered += boolToInt(r.StrategyOffered)
		rep.StrategyUsed += boolToInt(r.StrategyUsed)
		scores = append(scores, r.Score())
	}
	if len(scores) == 0 {
		return rep
	}
	sort.Ints(scores)
	sum := 0
	for _, s := range scores {
		sum += s
	}
	rep.Mean = float64(sum) / float64(len(scores))
	rep.Median = float64(percentile(scores, 50))
	rep.Min = scores[0]
	rep.Max = scores[len(scores)-1]
	rep.P90 = percentile(scores, 90)
	rep.Rejects = float64(rejects) / float64(len(scores))
	return rep
}

// percentile uses the nearest-rank method: with 20 samples, p90 is the 18th
// sorted value. Interpolation would imply a precision the sample size does not
// have.
func percentile(sorted []int, p int) int {
	if len(sorted) == 0 {
		return 0
	}
	idx := (p*len(sorted) + 99) / 100
	if idx < 1 {
		idx = 1
	}
	if idx > len(sorted) {
		idx = len(sorted)
	}
	return sorted[idx-1]
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// FormatTable renders the reports as something you can read at a glance, with
// the per-task delta between the two arms. The delta is the actual finding; the
// two columns on their own are just bookkeeping.
func FormatTable(reports []Report) string {
	byTask := map[string]map[bool]Report{}
	order := []string{}
	for _, r := range reports {
		if byTask[r.Task] == nil {
			byTask[r.Task] = map[bool]Report{}
			order = append(order, r.Task)
		}
		byTask[r.Task][r.Memory] = r
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%-34s %-4s %4s %4s %6s %7s %4s %6s %10s\n",
		"TASK", "MEM", "RUNS", "OK", "COST", "MEDIAN", "P90", "REJECT", "STRATEGIES")
	for _, task := range order {
		for _, on := range []bool{false, true} {
			r, ok := byTask[task][on]
			if !ok {
				continue
			}
			label := "off"
			if on {
				label = "on"
			}
			fmt.Fprintf(&b, "%-34s %-4s %4d %4d %6.2f %7.0f %4d %6.2f %6d/%-3d\n",
				task, label, r.Runs, r.Success, r.Mean, r.Median, r.P90, r.Rejects,
				r.StrategyUsed, r.StrategyOffered)
		}
		off, hasOff := byTask[task][false]
		on, hasOn := byTask[task][true]
		if hasOff && hasOn {
			d := off.Mean - on.Mean
			verdict := "no change"
			switch {
			case d > 0.5:
				verdict = fmt.Sprintf("strategy saves %.2f calls/run", d)
			case d < -0.5:
				verdict = fmt.Sprintf("strategy COSTS %.2f calls/run", -d)
			}
			fmt.Fprintf(&b, "%-34s   -> %s\n\n", "", verdict)
		}
	}
	return b.String()
}

// FormatTrend renders one row per task per phase, which is the shape that
// answers "does this survive the site changing".
//
// FormatTable is right for a single stable site: two arms, one number each. It
// cannot show the thing a phased run exists to show, because averaging across a
// phase where the strategy was correct, a phase where it was stale, and a phase
// where it had been rebuilt produces one number that describes none of them.
func FormatTrend(reports []Report) string {
	type key struct{ task, phase string }
	pairs := map[key][2]Report{}
	var order []key
	for _, r := range reports {
		k := key{r.Task, r.Phase}
		if _, ok := pairs[k]; !ok {
			pairs[k] = [2]Report{}
			order = append(order, k)
		}
		slot := pairs[k]
		if r.Memory {
			slot[1] = r
		} else {
			slot[0] = r
		}
		pairs[k] = slot
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%-34s %-26s %7s %7s %8s %7s\n",
		"TASK", "PHASE", "OFF", "ON", "SAVED", "ON OK")
	for _, k := range order {
		off, on := pairs[k][0], pairs[k][1]
		saved := off.Mean - on.Mean
		okRatio := "-"
		if on.Runs > 0 {
			okRatio = fmt.Sprintf("%d/%d", on.Success, on.Runs)
		}
		fmt.Fprintf(&b, "%-34s %-26s %7.2f %7.2f %8.2f %7s\n",
			k.task, k.phase, off.Mean, on.Mean, saved, okRatio)
	}
	return b.String()
}
