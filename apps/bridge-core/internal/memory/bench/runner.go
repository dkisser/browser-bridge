// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"browser-bridge/internal/core"
	"browser-bridge/internal/memory"
)

// RunAll is the A-layer benchmark: a deterministic site, a disciplined agent,
// and the two arms differing only in whether the store is consulted.
//
// The two arms share one store, because that is the honest arrangement: a
// strategy learned during the "off" repetitions is still there for the "on"
// ones. Running them against separate stores would measure a store that never
// accumulates, which is not the thing that ships.
//
// Repetitions are interleaved (off, on, off, on) rather than run in two blocks.
// Sequential blocks would attribute any drift in the fixture to the arm, and the
// whole point of averaging is to not be fooled by that.
func RunAll(dir string, reps int) ([]Result, error) {
	return run(dir, reps, siteV1)
}

// Options configures a phased run.
type Options struct {
	// Reps is the total number of repetitions, split evenly across Phases.
	Reps int
	// Phases names each stretch of repetitions. A site constructor is looked up
	// per phase, so a run can change the site underneath a strategy mid-flight.
	Phases []Phase
}

// Phase is one stretch of repetitions against one version of the site.
//
// The store is shared by every phase of a run and starts clean: the phases are
// about what happens to a strategy as the site changes under it, which is the
// whole point of the schedule. There is deliberately no per-phase "start fresh"
// knob — a phase that wiped the store would be measuring nothing, since a
// strategy cannot go stale if there is no strategy. The knob existed once and
// was never read, which is worse than never having it: it documented a guard
// that did not guard.
type Phase struct {
	Name string
	// Build returns the site for an attempt in this phase.
	Build func() *Site
}

func siteV1() *Site { return NewFixture() }

func siteV2() *Site {
	s := NewFixture()
	s.Redeploy()
	return s
}

// Phases returns the default schedule: train on the original site, then
// redesign it underneath the strategy, then stay redesigned long enough for the
// agent to learn the new page's strategy.
//
// The middle phase is the interesting one. A strategy written against v1 must
// stop being trusted the moment the containers are renamed and re-classed, and
// the agent must fall back to looking for itself — a wrong strategy is worse
// than no strategy, so "the feature notices" is a result in its own right and
// not a footnote to the recovery in the third phase.
//
// The third phase is where the recovery shows up: the agent has re-learned the
// redesigned page in the phase before, so the pull answers with a strategy that
// fits, and the cost falls again.
func Phases(train, stale, recover int) []Phase {
	var out []Phase
	if train > 0 {
		out = append(out, Phase{Name: "trained on v1", Build: siteV1})
	}
	if stale > 0 {
		out = append(out, Phase{Name: "v1 strategy, site redesigned", Build: siteV2})
	}
	if recover > 0 {
		out = append(out, Phase{Name: "strategy rebuilt on v2", Build: siteV2})
	}
	return out
}

func run(dir string, reps int, build func() *Site) ([]Result, error) {
	if reps <= 0 {
		return nil, fmt.Errorf("bench: repetitions must be positive")
	}
	return runPhases(dir, reps, []Phase{{Name: "v1", Build: build}})
}

func runPhases(dir string, total int, phases []Phase) ([]Result, error) {
	if total <= 0 {
		return nil, fmt.Errorf("bench: repetitions must be positive")
	}
	if len(phases) == 0 {
		return nil, fmt.Errorf("bench: no phases")
	}
	per := total / len(phases)
	if per == 0 {
		return nil, fmt.Errorf("bench: %d repetitions is fewer than the %d phases", total, len(phases))
	}
	// Anything left over goes to the first phase rather than being dropped, so
	// the caller gets the repetitions it asked for.
	counts := make([]int, len(phases))
	for i := range counts {
		counts[i] = per
	}
	for i := 0; i < total-per*len(phases); i++ {
		counts[i%len(phases)]++
	}

	m, err := memory.New(memory.Options{DataDir: dir, BrowserID: "bench"})
	if err != nil {
		return nil, err
	}
	defer func() { _ = m.Close() }()

	tasks := Tasks()
	var out []Result
	for pi, phase := range phases {
		for r := 0; r < counts[pi]; r++ {
			for _, on := range []bool{false, true} {
				for _, task := range tasks {
					site := phase.Build()
					res := attempt(m, site, task, on, pi, r)
					res.Version = site.Version
					res.Phase = phase.Name
					out = append(out, res)
				}
			}
		}
	}
	return out, nil
}

// RunPhases is the A-layer benchmark with a site that changes underneath the
// strategy partway through. See Phases.
func RunPhases(dir string, opts Options) ([]Result, error) {
	return runPhases(dir, opts.Reps, opts.Phases)
}

// store is the daemon's memory API, seen from the harness.
//
// Every method here is a call the daemon itself makes, so the harness cannot
// drift away from the store's real behaviour without failing: the pull is
// memory.Manager.Pull, the recall is bound by memory.Manager.ResolveRead, and
// the learning is memory.Manager.FinishRead followed by the feedback the
// operation id is filed against.
//
// The store's own write path is the only one there is. Nothing here writes to
// the card file: a strategy that did not come out of the store's admission
// rules would not be a strategy the daemon could serve.
type store struct{ m *memory.Manager }

func (s store) Pull(host, url string) (memory.PullResult, error) { return s.m.Pull(host, url) }

func (s store) Bind(cmd *core.CommandPayload) error { return s.m.ResolveRead(cmd) }

func (s store) Finish(cmd core.CommandPayload, obs core.Observation, p core.ResponsePayload) *core.LearningInfo {
	return s.m.FinishRead(cmd, obs, p)
}

func (s store) Feedback(cmd core.CommandPayload) (any, error) { return s.m.MemoryRequest(cmd) }

func (s store) Pointer(command, host string, tabID int) *core.MemoryPointer {
	return s.m.LandingPointer(command, host, tabID)
}

// The envelope prefix carries the arm and the tab id is per-attempt. Both are
// load-bearing rather than cosmetic. Sharing an envelope id across arms made the
// two attempts indistinguishable in the stream, so a procedure's evidence listed
// the same envelope twice and its 'Successes' — the counter that is supposed to
// mean "two independent attempts agreed on this" — was incremented by the other
// arm of the *same* attempt. Sharing a tab did the same thing to the digest: the
// memory arm's landing was checked against the no-memory arm's page, which
// happens to be the same synthetic page and would not be on a real one.
//
// A trace the benchmark produces has to look like a session someone could have
// had, because "it runs the real store over the real records" is the entire
// claim. Colliding identifiers are a trace no session could produce.
// recordSeq keeps envelope ids unique across a whole run, including across
// arms and attempts that share a prefix.
var recordSeq atomic.Int64

// attempt is one repetition of one task in one arm.
func attempt(m *memory.Manager, site *Site, task Task, on bool, phase, rep int) Result {
	env := fmt.Sprintf("p%d-r%d-a%d-%s", phase, rep, boolToArm(on), task.Name)
	tabID := phase*1_000_000 + rep*1_000 + boolToArm(on)*100
	sess := &Session{
		Site:  site,
		TabID: tabID,
		Record: func(command, target string, ok bool, text string) {
			// A snapshot's result *is* the page, and the page is the only thing
			// a strategy can be written from. Recording it as a generic text
			// result would leave the store with no structure and no strategy
			// would ever exist.
			if command == "snapshot" {
				snapText, _, nodes := site.Snapshot()
				recordSnapshot(m, env, tabID, site.Host, snapText, nodes)
				return
			}
			recordCall(m, env, tabID, site.Host, command, target, ok, text)
		},
	}
	// The arm that uses memory gets the store; the arm that does not gets
	// nothing at all, so it neither pulls nor learns. That is the whole
	// difference between the two columns of the report.
	if on {
		sess.Memory = store{m}
	}

	// The protocol's opening moves. The store is driven through the same Record
	// path as everything else, so the trace is exactly what the router would
	// have written — including the calls the task makes, which are the only
	// ones that can earn a strategy.
	sess.call("navigate")
	snap, _, _ := site.Snapshot()
	sess.call("snapshot")
	sess.pending = snap

	return Result{
		Task:            task.Name,
		Memory:          on,
		Success:         task.Run(sess),
		Calls:           len(sess.calls),
		Failures:        sess.failures,
		StrategyOffered: sess.strategyOffered,
		StrategyUsed:    sess.strategyUsed,
	}
}

// call records one of the protocol's opening moves and takes whatever the
// store advertises.
//
// Only navigate and snapshot go through here, and neither addresses an element,
// so neither can be rejected — which is why there is no target and no success
// flag. Element-addressing calls are recorded by spend, where the outcome is
// known.
//
// The landing is where the store says "this host has learned something, pull
// it". It is a pointer and never the knowledge itself (ADR-0064), so the
// agent's next move is a pull, not a read.
func (s *Session) call(op string) {
	s.spend(op, "", true, "")
	if s.Memory == nil {
		return
	}
	if ptr := s.Memory.Pointer(op, s.Site.Host, s.tabID()); ptr != nil {
		s.pointer = ptr
	}
}

// pendingSnapshot is the snapshot the protocol already paid for, kept so the
// scripted agent reads the same text the store parsed. Parsing it twice would
// be cheaper to write and would be measuring a different thing: the store only
// ever sees one rendering, and so must the agent.
func (s *Session) pendingSnapshot() string { return s.pending }

func recordSnapshot(m *memory.Manager, prefix string, tabID int, host, snap string, nodes int) {
	env := prefix + "-snap"
	m.RecordCommand(env, "snapshot", host, tabID, nil)
	m.RecordResult(env, "snapshot", host, tabID, core.ResponsePayload{
		Status: "ok",
		Data: mustJSON(map[string]any{
			"snapshot": snap, "truncated": false,
			"nodes_total": nodes, "nodes_emitted": nodes, "tier": 0,
		}),
	})
}

// recordCall writes one element-addressing call to the trace. The command names
// are the *wire* names, not the MCP tool names: the router records what the
// extension said, and an earlier version of this harness recorded "get_text",
// which no extension has ever sent. The store switched on the wire name when it
// decided what a call was for, so every entry came out labelled "get_text
// target", the note never matched anything the agent looked for, and both arms
// scored identically at zero.
func recordCall(m *memory.Manager, prefix string, tabID int, host, command, target string, ok bool, text string) {
	// One id per call, never per command name. prefix-command collides the
	// moment a task issues the same command twice, and the harness's own
	// invariant is that a trace must look like a session someone could have
	// had: colliding identifiers are a trace no session could produce.
	env := fmt.Sprintf("%s-%s-%d", prefix, command, recordSeq.Add(1))
	params := map[string]any{}
	if target != "" {
		params["selector"] = target
	}
	m.RecordCommand(env, command, host, tabID, params)
	if ok {
		m.RecordResult(env, command, host, tabID, core.ResponsePayload{
			Status: "ok",
			Data:   mustJSON(map[string]any{"text": text}),
		})
		return
	}
	m.RecordResult(env, command, host, tabID, core.ResponsePayload{
		Status: "error", Error: "element_not_found",
		Message: "No element matches " + target + ".",
	})
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// SummarizeByPhase is the same aggregation, split by phase. A run with one
// phase is indistinguishable from Summarize; a run with three is the shape that
// shows a redesign being survived.
func SummarizeByPhase(results []Result) []Report {
	phases := []string{}
	seen := map[string]bool{}
	grouped := map[string]map[string]map[bool][]Result{}
	for _, r := range results {
		if !seen[r.Phase] {
			seen[r.Phase] = true
			phases = append(phases, r.Phase)
		}
		if grouped[r.Task] == nil {
			grouped[r.Task] = map[string]map[bool][]Result{}
		}
		if grouped[r.Task][r.Phase] == nil {
			grouped[r.Task][r.Phase] = map[bool][]Result{}
		}
		grouped[r.Task][r.Phase][r.Memory] = append(grouped[r.Task][r.Phase][r.Memory], r)
	}
	var out []Report
	for _, task := range taskOrder(results) {
		for _, phase := range phases {
			byArm, ok := grouped[task][phase]
			if !ok {
				continue
			}
			for _, on := range []bool{false, true} {
				if rs, ok := byArm[on]; ok {
					out = append(out, summarize(task, on, rs))
				}
			}
		}
	}
	return out
}

func taskOrder(results []Result) []string {
	var order []string
	seen := map[string]bool{}
	for _, r := range results {
		if !seen[r.Task] {
			seen[r.Task] = true
			order = append(order, r.Task)
		}
	}
	return order
}

// WriteJSONL appends the raw results so a trend can be recomputed later without
// re-running anything. This is the difference between a measurement and a claim.
func WriteJSONL(path string, results []Result) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	for _, r := range results {
		rec := map[string]any{
			"at":              time.Now().UnixMilli(),
			"mode":            "fixture",
			"task":            r.Task,
			"memory":          r.Memory,
			"ok":              r.Success,
			"calls":           r.Calls,
			"failures":        r.Failures,
			"strategyOffered": r.StrategyOffered,
			"strategyUsed":    r.StrategyUsed,
			"cost":            r.Score(),
			"siteVersion":     r.Version,
			"phase":           r.Phase,
		}
		if err := enc.Encode(rec); err != nil {
			return err
		}
	}
	return nil
}

// Summarize groups results by task and arm.
func Summarize(results []Result) []Report {
	grouped := map[string]map[bool][]Result{}
	order := []string{}
	for _, r := range results {
		if grouped[r.Task] == nil {
			grouped[r.Task] = map[bool][]Result{}
			order = append(order, r.Task)
		}
		grouped[r.Task][r.Memory] = append(grouped[r.Task][r.Memory], r)
	}
	out := make([]Report, 0, len(order))
	for _, task := range order {
		for _, on := range []bool{false, true} {
			if rs, ok := grouped[task][on]; ok {
				out = append(out, summarize(task, on, rs))
			}
		}
	}
	return out
}

// boolToArm gives each arm a stable index for the envelope prefix and the tab
// id, so a trace from this harness is one a real session could have produced.
func boolToArm(on bool) int {
	if on {
		return 1
	}
	return 0
}
