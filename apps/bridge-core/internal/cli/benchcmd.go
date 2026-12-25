// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

//go:build bench

package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"browser-bridge/internal/memory"
	"browser-bridge/internal/memory/bench"
)

// `bridge memory bench` exists because "the strategy is offered" and "the
// strategy helps" are different claims, and only the second one is worth
// anything.
//
// It has two halves, and they are deliberately different in kind.
//
// The fixture half is a deterministic synthetic site driven through the real
// Manager — the same capture, the same learner, the same renderer, with only
// the browser replaced. It answers whether the plumbing works and roughly how
// much there is to win, and it answers it identically every time, so a change in
// the trend is a change in the mechanism. What it cannot answer is whether this
// helps *your* agent, because its agent is a script.
//
// The live half is that other half. You run the task in a real agent against a
// real site, then report one line back. Everything expensive — how many calls
// it took, how many the browser refused, whether a strategy was even on offer —
// is read out of the trace the daemon already wrote, not taken on trust. The
// only thing you supply is the part the trace cannot know: whether the task
// succeeded, and whether the agent actually used the strategy it was handed.
//
// That split is the whole design. Asking a human to count calls is how a
// baseline ends up being a guess, and a guessed baseline cannot show a
// regression.

// benchLogName is where results accumulate. It is a plain JSONL file under the
// data dir, so a trend is recomputable without re-running anything, and so a
// run can be read with nothing but `tail`.
const benchLogName = "bench.jsonl"

func newMemoryBenchCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bench",
		Short: "Measure whether learned read strategies actually change what an agent does",
		Long: "Measure whether the learned read strategies change what an agent does on a site\n" +
			"it has already used.\n\n" +
			"Two halves, and they answer different questions:\n\n" +
			"  (default)          a deterministic fixture site driven through the real\n" +
			"                     learner. Same numbers every run, so a change in the trend\n" +
			"                     is a change in the mechanism. Measures the plumbing, not\n" +
			"                     an LLM.\n" +
			"  record / report    you run a task in a real agent and report one line back;\n" +
			"                     the call and failure counts are read out of the trace the\n" +
			"                     daemon already wrote. This is the half that measures a real\n" +
			"                     agent.\n\n" +
			"Results accumulate in " + benchLogName + " under the data dir, append-only.",
	}
	cmd.AddCommand(
		newBenchRunCommand(),
		newBenchRecordCommand(),
		newBenchReportCommand(),
	)
	return cmd
}

func benchLogPath() (string, error) {
	env, err := EnvFromOSEnv()
	if err != nil {
		return "", err
	}
	return filepath.Join(env.DataDir(), benchLogName), nil
}

// --- fixture half --------------------------------------------------------------

func newBenchRunCommand() *cobra.Command {
	var (
		train   int
		stale   int
		rebuild int
		out     string
		keep    bool
	)
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the deterministic fixture benchmark (no browser, no LLM, no network)",
		Long: "Run the deterministic fixture benchmark.\n\n" +
			"A synthetic mail page is built with the difficulty the real one had — the\n" +
			"message subjects are not in the Pseudo-tree, the per-row controls are\n" +
			"unnamed, and four different containers all accept a read — and it is driven\n" +
			"through the real Manager, so capture, learning and recall all run exactly as\n" +
			"they do in the daemon. Only the browser is replaced.\n\n" +
			"By default the site is redesigned underneath the strategy partway through, which\n" +
			"is the only way to see whether a stale strategy costs calls or costs\n" +
			"correctness. Pass --stale 0 --rebuild 0 for the single-phase run.\n\n" +
			"The benchmark's own store is a throwaway directory. It never touches the real\n" +
			"strategies, so this cannot corrupt what the daemon has learned.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if train+stale+rebuild == 0 {
				return fmt.Errorf("bench: nothing to run — set --train, --stale or --rebuild")
			}
			dir, err := os.MkdirTemp("", "bridge-bench-")
			if err != nil {
				return err
			}
			if !keep {
				defer func() { _ = os.RemoveAll(dir) }()
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Store kept at %s\n", dir)
			}

			reps := train + stale + rebuild
			phases := bench.Phases(train, stale, rebuild)
			results, err := bench.RunPhases(dir, bench.Options{Reps: reps, Phases: phases})
			if err != nil {
				return err
			}
			outw := cmd.OutOrStdout()
			fmt.Fprintf(outw, "%d repetitions x %d tasks x 2 arms, across %d phase(s)\n\n",
				reps, len(bench.Tasks()), len(phases))
			fmt.Fprint(outw, bench.FormatTable(bench.Summarize(results)))
			if len(phases) > 1 {
				fmt.Fprint(outw, "\nBy phase — the shape that matters is whether the saving dips when\nthe site is redesigned and comes back after the learner has seen the new one:\n\n")
				fmt.Fprint(outw, bench.FormatTrend(bench.SummarizeByPhase(results)))
			}

			path := out
			if path == "" {
				path, err = benchLogPath()
				if err != nil {
					return err
				}
			}
			if err := bench.WriteJSONL(path, results); err != nil {
				return err
			}
			fmt.Fprintf(outw, "\nAppended %d results to %s\n", len(results), path)
			return nil
		},
	}
	cmd.Flags().IntVar(&train, "train", 3, "repetitions against the original site, to build a strategy")
	cmd.Flags().IntVar(&stale, "stale", 1, "repetitions with the site redesigned underneath the strategy")
	cmd.Flags().IntVar(&rebuild, "rebuild", 3, "further repetitions on the new site, to rebuild the strategy")
	cmd.Flags().StringVar(&out, "out", "", "append results here instead of the data dir (default "+benchLogName+")")
	cmd.Flags().BoolVar(&keep, "keep-store", false, "keep the throwaway store so its strategies can be read with `bridge memory show`")
	return cmd
}

// --- live half ----------------------------------------------------------------

func newBenchRecordCommand() *cobra.Command {
	var (
		host     string
		task     string
		ok       bool
		strategy string
		since    time.Duration
		calls    int
		failures int
		note     string
	)
	cmd := &cobra.Command{
		Use:   "record",
		Short: "Report one real task back, after running it in your agent",
		Long: "Report one real task back, after running it in an agent against a live site.\n\n" +
			"You supply only what the trace cannot know — whether the task succeeded and\n" +
			"whether the agent used the strategy it was handed. The call and failure counts\n" +
			"are read out of the recorded trace for the last --since window, so a baseline\n" +
			"is not a number you counted by hand.\n\n" +
			"Pass --calls or --failures as well and the two are cross-checked: a mismatch\n" +
			"means the window covered the wrong stretch of session, which is the most\n" +
			"common way a hand-rolled baseline quietly becomes wrong.\n\n" +
			"Example:\n" +
			"  bridge memory bench record --host news.google.com \\\n" +
			"    --task 'find todays top story' --ok --strategy used",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if task == "" {
				return fmt.Errorf("bench: --task is required; the name has to be stable or the trend cannot group it")
			}
			if strategy == "" {
				return fmt.Errorf("bench: --strategy is required (used, ignored or none); " +
					"it is the arm a run belongs to, and an omitted flag used to be scored " +
					"as \"none\" — which files a run under the no-strategy arm even when the " +
					"trace shows a strategy was handed over, and reports crossCheck: true " +
					"while doing it, because unstated is not the same claim as none")
			}
			if strategy != "used" && strategy != "ignored" && strategy != "none" {
				return fmt.Errorf("bench: --strategy must be one of used, ignored, none")
			}
			if host != "" {
				h := memory.Host(host)
				if h == "" {
					return fmt.Errorf("bench: %q is not a host name (a bare hostname, not a URL)", host)
				}
				host = h
			}
			if since <= 0 {
				return fmt.Errorf("bench: --since must be positive (e.g. --since 10m)")
			}
			env, err := EnvFromOSEnv()
			if err != nil {
				return err
			}
			// Read-only: record feeds the trend from the trace the daemon
			// already wrote. It must work while the service is live, and it
			// must not become a second writer of the store.
			stream := memory.OpenStreamRead(env.DataDir())

			window, err := traceWindow(stream, host, since)
			if err != nil {
				return err
			}
			// A window that caught no calls at all is a mis-timed --since or a
			// mistyped --host, not a run. Recording it would put a row in
			// bench.jsonl — the artifact the trend is recomputed from — saying
			// an agent made zero calls and everything cross-checked.
			if window.Calls == 0 {
				fmt.Fprintf(cmd.OutOrStdout(),
					"No calls in the last %s%s. Nothing recorded — widen --since%s.\n",
					since, hostSuffix(host), hostHint(host))
				return nil
			}
			outw := cmd.OutOrStdout()
			fmt.Fprintf(outw, "Trace over the last %s: %d call(s), %d rejected",
				since, window.Calls, window.Failures)
			if window.Soft > 0 {
				fmt.Fprintf(outw, ", %d oversized read(s)", window.Soft)
			}
			fmt.Fprintln(outw, ".")
			if window.Recommended+window.Adopted+window.Validated+window.Invalid > 0 {
				fmt.Fprintf(outw, "Read strategies: %d recommended, %d attempts, %d executed successfully, %d confirmed, %d invalid.\n", window.Recommended, window.Adopted, window.Executed, window.Validated, window.Invalid)
			}
			if strategy != "none" {
				fmt.Fprintf(outw, "Strategy was %s; the trace shows %d pull(s) handing one over and %d execution(s).\n",
					strategy, window.Recommended, window.Adopted)
			}
			rec := map[string]any{
				"at":                time.Now().UnixMilli(),
				"mode":              "live",
				"task":              task,
				"host":              host,
				"ok":                ok,
				"memory":            strategy == "used",
				"strategyOffered":   window.Recommended > 0,
				"recommendations":   window.Recommended,
				"adoptions":         window.Adopted,
				"executions":        window.Executed,
				"validations":       window.Validated,
				"invalid":           window.Invalid,
				"strategiesOffered": window.Recommended,
				"strategyUsed":      strategy == "used",
				"calls":             window.Calls,
				"failures":          window.Failures,
				"soft":              window.Soft,
				// Same unit as the fixture half: every call, and the budget on
				// top when the attempt failed. A live run whose every call was
				// rejected used to record cost 0 — the cheapest possible run, and
				// the one regression this half exists to catch.
				"cost":        liveCost(window.Calls, ok),
				"window":      since.String(),
				"callsReport": calls,
			}
			if note != "" {
				rec["note"] = note
			}
			var mismatches []string
			if calls > 0 && calls != window.Calls {
				mismatches = append(mismatches, fmt.Sprintf("you reported %d calls, the trace shows %d", calls, window.Calls))
			}
			if failures > 0 && failures != window.Failures {
				mismatches = append(mismatches, fmt.Sprintf("you reported %d failures, the trace shows %d", failures, window.Failures))
			}
			// Only one half of the arm is cross-checkable, and the reason
			// is worth stating rather than papering over.
			//
			// A pull that hands a strategy over is recorded in the trace
			// only when the daemon did the pulling. `bridge memory show` reads the
			// store in the CLI's own process — it cannot write the trace,
			// because the daemon holds the one writer lock on the data
			// directory — so a run that pulled with the CLI and then read
			// the stored structural selector leaves no pull record at all.
			// Checking "used" against the trace would file that run, which
			// ADR-0064 blesses, as a measurement of the wrong stretch of
			// session.
			//
			// The other half stays: a daemon-side pull that handed a
			// strategy over contradicts "none" whatever the agent says.
			if strategy == "none" && window.Recommended > 0 {
				mismatches = append(mismatches, "you said no strategy was offered but the trace window contains a pull that handed one over")
			}
			rec["crossCheck"] = len(mismatches) == 0
			if len(mismatches) > 0 {
				rec["mismatches"] = mismatches
			}

			path, err := benchLogPath()
			if err != nil {
				return err
			}
			if err := appendJSONL(path, rec); err != nil {
				return err
			}
			for _, msg := range mismatches {
				fmt.Fprintf(outw, "  ! %s\n", msg)
			}
			if len(mismatches) > 0 {
				fmt.Fprintf(outw, "\nRecorded, with the disagreement noted. A trend built on this window\nwould be measuring the wrong stretch of session — re-record it with a --since\nthat covers exactly the task.\n")
			} else {
				fmt.Fprintf(outw, "\nRecorded to %s\n", path)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "restrict the trace window to this host (default: all)")
	cmd.Flags().StringVar(&task, "task", "", "stable name for the task, so results group into a trend")
	cmd.Flags().BoolVar(&ok, "ok", false, "the task succeeded; omit for a failure")
	cmd.Flags().StringVar(&strategy, "strategy", "", "what the agent did with the strategy: used, ignored, or none")
	cmd.Flags().DurationVar(&since, "since", 10*time.Minute, "how far back to read the trace for")
	cmd.Flags().IntVar(&calls, "calls", 0, "cross-check: the call count you counted yourself")
	cmd.Flags().IntVar(&failures, "failures", 0, "cross-check: the failure count you counted yourself")
	cmd.Flags().StringVar(&note, "note", "", "free text kept with the record")
	return cmd
}

// traceCounts is what the recorded trace says happened in a window.
type traceCounts struct {
	Recommended, Adopted, Executed, Validated, Invalid int
	// Calls is every response in the window, not only the ones the browser
	// accepted. bench.Score() already made this call — "scoring only rejections
	// made a wasted call free" — and the live half has to agree with it, or the
	// two write different units into the same column.
	Calls int
	// Failures is the subset the browser actually rejected. An oversized read
	// (OutcomeSoft) is not one: the browser returned it, and an agent spent a
	// call getting a page of chrome back. It is counted in Calls, which is
	// where its cost lives.
	Failures  int
	Soft      int
	Commands  int
	ByCommand map[string]int
}

// traceWindow reads the whole stream and counts the calls in the window. The
// stream is read from the start rather than from the learner's cursor: the
// cursor is the *learner's* position and using it here would mean counting
// nothing on a machine where the learner has already caught up.
//
// A recommendation is counted from the stream rather than asked of the agent,
// and that is the one number an agent genuinely cannot report about itself. An
// agent that did not notice the strategy, or that ignored it, will happily say
// there was never one — and a baseline built on that says recall is broken when
// the recall was fine and the agent was not.
func hostSuffix(host string) string {
	if host == "" {
		return " on any host"
	}
	return " on " + host
}

func hostHint(host string) string {
	if host == "" {
		return ""
	}
	return ", or drop --host"
}

// liveCost scores a live attempt in the same unit the fixture half writes into
// the same column: every call, plus the budget on top when it failed.
//
// It exists because an earlier version charged only the calls the browser
// accepted, so a run where a strategy was offered and every call was rejected came
// out at cost 0 — the cheapest possible run, recorded as the best one in the
// trend, for the exact situation this half exists to detect. bench.Score() had
// already made this call for the fixture; the live half was the outlier.
func liveCost(calls int, ok bool) int {
	if ok {
		return calls
	}
	return calls + bench.Budget
}

func traceWindow(stream *memory.Stream, host string, since time.Duration) (traceCounts, error) {
	out := traceCounts{ByCommand: map[string]int{}}
	cutoff := time.Now().Add(-since).UnixMilli()
	from := int64(0)
	for {
		recs, next, _, err := stream.ReadFrom(from)
		if err != nil {
			return out, err
		}
		for _, r := range recs {
			if r.AtMs < cutoff {
				continue
			}
			if host != "" && r.Host != host {
				continue
			}
			switch r.Kind {
			case memory.KindRecommendation:
				out.Recommended++
			case memory.KindAdoption:
				out.Adopted++
				if r.Outcome == memory.OutcomeOK {
					out.Executed++
				}
			case memory.KindFeedback:
				switch r.Outcome {
				case "success":
					out.Validated++
				case "invalid":
					out.Invalid++
				}
			case memory.KindResponse:
				out.Commands++
				out.Calls++
				out.ByCommand[r.Command]++
				switch r.Outcome {
				case memory.OutcomeError:
					out.Failures++
				case memory.OutcomeSoft:
					out.Soft++
				}
			}
		}
		if next <= from || len(recs) == 0 {
			break
		}
		from = next
	}
	return out, nil
}

func newBenchReportCommand() *cobra.Command {
	var (
		mode string
		min  int
	)
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Aggregate what has been recorded so far",
		Long: "Aggregate the recorded results into a trend.\n\n" +
			"Groups by mode, task and arm, and reports the mean call cost, the success\n" +
			"rate, and how often a strategy was offered at all. The last of those matters\n" +
			"most: a cost improvement alongside a collapse in strategies offered is a\n" +
			"different regression from the strategy simply not helping.\n\n" +
			"Mode is part of the group key and never a column averaged across. A fixture\n" +
			"run and a live run of the same task are two different experiments — a\n" +
			"script on a synthetic page, and an agent on a real site — and one number\n" +
			"for both describes neither.\n\n" +
			"A live record whose window held no calls is left out and counted\n" +
			"separately: the window missed the task, which is what the cross-check is\n" +
			"for, and averaging its zero in would drag a real mean toward a number no\n" +
			"agent ever spent.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if mode != "all" && mode != "fixture" && mode != "live" {
				return fmt.Errorf("bench: --mode must be one of all, fixture, live")
			}
			path, err := benchLogPath()
			if err != nil {
				return err
			}
			recs, err := readJSONL(path)
			if err != nil {
				return err
			}
			outw := cmd.OutOrStdout()
			if len(recs) == 0 {
				fmt.Fprintf(outw, "Nothing recorded yet (%s does not exist).\n\nRun `bridge memory bench run` for the fixture baseline, or\n`bridge memory bench record` after a task in a live agent.\n", path)
				return nil
			}

			type group struct {
				task         string
				mode         string
				memory       bool
				runs         int
				ok           int
				calls        int
				withStrategy int
				bad          int
			}
			groups := map[string]*group{}
			var order []string
			skipped := 0
			for _, r := range recs {
				m, _ := r["mode"].(string)
				if mode != "all" && m != mode {
					continue
				}
				task, _ := r["task"].(string)
				if task == "" {
					continue
				}
				withStrategy, _ := r["memory"].(bool)
				// A live record whose window contained no calls at all is not
				// a measurement of anything — the window missed the task,
				// which is exactly what the cross-check exists to catch.
				// Averaging its zero in would drag a real mean toward a number
				// no agent ever spent, so it is counted and left out.
				//
				// The test is deliberately "no calls", not "no successful
				// calls": an agent offered a strategy and rejected on every
				// single call is a data point, and it is the worst one there is. It
				// used to read as 0 calls here, be skipped as a mis-windowed
				// run, and cost 0 on the way into the trend.
				if m == "live" {
					n, isNum := r["calls"].(float64)
					f, isNum2 := r["failures"].(float64)
					if !isNum || !isNum2 || n+f == 0 {
						skipped++
						continue
					}
				}
				// Mode is part of the key, never a column to average across. A
				// fixture run and a live run of the same task are two different
				// experiments — a script on a synthetic page, and an agent on a
				// real site — and their mean describes neither. The first
				// version of this report grouped on (task, arm) and blended them
				// into one number, which is the whole mistake the two halves of
				// this command exist to keep apart.
				key := m + "\x00" + task + "\x00" + strconv.FormatBool(withStrategy)
				g := groups[key]
				if g == nil {
					g = &group{task: task, mode: m, memory: withStrategy}
					groups[key] = g
					order = append(order, key)
				}
				g.runs++
				if b, _ := r["ok"].(bool); b {
					g.ok++
				}
				if n, ok := r["calls"].(float64); ok {
					g.calls += int(n)
				}
				if b, _ := r["strategyOffered"].(bool); b {
					g.withStrategy++
				}
				if mms, ok := r["mismatches"].([]any); ok && len(mms) > 0 {
					g.bad++
				}
			}
			sort.Strings(order)
			kept := 0
			for _, key := range order {
				g := groups[key]
				if g.runs < min {
					continue
				}
				kept++
				arm := "no strategy"
				if g.memory {
					arm = "strategy  "
				}
				mean := float64(g.calls) / float64(g.runs)
				note := ""
				if g.bad > 0 {
					note = fmt.Sprintf("  ! %d record(s) failed cross-check", g.bad)
				}
				fmt.Fprintf(outw, "%-8s %-34s %-8s runs %-4d ok %-8s mean calls %6.2f  strategy offered %d/%d%s\n",
					g.mode, g.task, arm, g.runs, fmt.Sprintf("%d/%d", g.ok, g.runs), mean, g.withStrategy, g.runs, note)
			}
			if kept == 0 {
				fmt.Fprintf(outw, "No records matched --mode %s (with at least %d run(s) per group).\n", mode, min)
			}
			if skipped > 0 {
				fmt.Fprintf(outw, "\n%d live record(s) left out: the trace window held no calls, so the\nnumbers describe a stretch of session that was not the task. Re-record those\nwith a --since that covers it.\n", skipped)
			}
			fmt.Fprintf(outw, "\nFrom %s\n", path)
			return nil
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "all", "which records to include: all, fixture, live")
	cmd.Flags().IntVar(&min, "min-runs", 1, "hide groups with fewer runs than this")
	return cmd
}

// --- jsonl helpers -------------------------------------------------------------

// maxBenchLineBytes bounds one record's scanner buffer. A bench row is a task
// name, a host and a few numbers; anything larger is a corrupt line, and the
// scanner refusing to allocate for it is a better outcome than the OOM.
const maxBenchLineBytes = 1 << 20

func appendJSONL(path string, rec map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return nil
}

func readJSONL(path string) ([]map[string]any, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	// Line by line, skipping what will not parse, and saying how much was
	// skipped. The stream's own reader already made this choice (ADR-0020's
	// reader counts an unparseable line and moves on), and bench.jsonl is
	// machine-written by a human-invoked command — so a SIGKILL mid-append is a
	// torn tail, and a hand-edit is a bad line. Either way a whole report was
	// the wrong answer: there was nothing to repair it with, and the records
	// either side of the bad line were fine.
	var out []map[string]any
	skipped := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxBenchLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			skipped++
			continue
		}
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if skipped > 0 {
		fmt.Fprintf(os.Stderr, "warning: %d unreadable line(s) in %s were skipped\n", skipped, path)
	}
	return out, nil
}
