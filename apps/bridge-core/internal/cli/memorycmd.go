// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"browser-bridge/internal/memory"
)

// `bridge memory` is the human surface of the self-learning store (ADRs
// 0018-0022, ADR-0064). It exists because a store that rewrites itself needs
// a way to be argued with: an automatic update you cannot inspect, revert or
// delete is not reviewable, it is just drift.
//
// Every subcommand here works on files under $BB_HOME/data and needs no running
// service — which is the point. You must be able to see and remove a bad card
// when the daemon is the thing that is stuck.
//
// What the store holds is one kind of machine-learned content: read strategies
// scoped to a page view. `bridge memory show` is the pull, and `bridge memory
// search` is the pull through the running service — the only one that can
// hand back recall ids, because a recall id is a lease in the daemon's own
// process and this process is not it.
func newMemoryCommand(g *globals) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Inspect and manage the learned read strategies (self-learning store)",
		Long: "Inspect and manage what the control plane has learned about driving sites.\n\n" +
			"Feedback and search require the running service. Other commands work with the\n" +
			"service stopped. A strategy is a claim about a page that may be out of date, so\n" +
			"reading one before trusting it is the intended use.",
	}
	cmd.AddCommand(
		newMemoryListCommand(g),
		newMemoryShowCommand(g),
		newMemoryHistoryCommand(g),
		newMemoryRemoveCommand(g),
		newMemoryBenchCommand(),
	)
	cmd.AddCommand(onlineMemoryCommands(g)...)
	return cmd
}

// openStore resolves the card store. It is deliberately not fatal when the
// directory does not exist yet: an install that has never run a browser command
// has no cards, and that is not an error.
func openStore() (*memory.Store, error) {
	env, err := EnvFromOSEnv()
	if err != nil {
		return nil, err
	}
	store, err := memory.OpenStore(env.DataDir())
	if err != nil {
		return nil, err
	}
	return store, nil
}

func newMemoryListCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List every host with a learned strategy",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, err := openStore()
			if err != nil {
				return err
			}
			hosts := store.Hosts()
			if g != nil && g.json {
				type row struct {
					Host       string `json:"host"`
					Revision   int    `json:"revision"`
					UpdatedAt  string `json:"updatedAt"`
					Strategies int    `json:"strategies,omitempty"`
				}
				rows := make([]row, 0, len(hosts))
				for _, h := range hosts {
					card, ok := store.Get(h)
					if !ok {
						continue
					}
					// The key from the directory listing, not card.Host — the
					// same reason the MCP memory_list uses it (ADR-0039): a card
					// whose host field is stale would otherwise be listed under
					// a name that `memory show` then denies.
					rows = append(rows, row{
						Host:      h,
						Revision:  card.Revision,
						UpdatedAt: memory.FormatMs(card.UpdatedAtMs),
						// The same count the MCP row reports and the
						// landing's pointer announces: the strategies the
						// host can serve, not every entry the card holds.
						Strategies: memory.StrategyCount(card),
					})
				}
				return printJSONRows(cmd, g, rows)
			}
			if len(hosts) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No strategies yet. Drive a site and read a scoped target, then report the read as a success.")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "HOST\tREV\tUPDATED\tSTRATEGIES")
			for _, h := range hosts {
				card, ok := store.Get(h)
				if !ok {
					continue
				}
				fmt.Fprintf(w, "%s\t%d\t%s\t%d\n", h, card.Revision,
					memory.FormatMs(card.UpdatedAtMs), memory.StrategyCount(card))
			}
			return w.Flush()
		},
	}
}

func newMemoryShowCommand(g *globals) *cobra.Command {
	var raw bool
	cmd := &cobra.Command{
		Use:   "show <host> [url]",
		Short: "Pull the learned read strategies for a host",
		Long: "Pull the read strategies the control plane has learned for one host.\n\n" +
			"The url is the one you observed — the url a snapshot reports — and it narrows\n" +
			"the pull to the page view you are on. Without it every strategy for the host\n" +
			"is returned, labelled as matched to no page.\n\n" +
			"The conditions each strategy lists are UNVERIFIED: a pull reads the store and\n" +
			"checks nothing against a page, so a strategy is a hypothesis until it matches.\n\n" +
			"This command runs in its own process and cannot mint a recall id — a recall id is\n" +
			"a lease in the running daemon. Use the stored structural selector directly, or\n" +
			"`bridge memory search` for a recall id.\n\n" +
			"When a curated site guide exists (data/guides/<host>.md) it is printed after\n" +
			"the strategies — except with --raw, which stays the pull alone (ADR-0033).",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openStore()
			if err != nil {
				return err
			}
			host := memory.Host(args[0])
			if host == "" {
				return fmt.Errorf("%q is not a host name", args[0])
			}
			rawURL := ""
			if len(args) > 1 {
				rawURL = args[1]
			}
			env, err := EnvFromOSEnv()
			if err != nil {
				return err
			}
			// The pull, from the store. It reports a card that will not parse
			// as the error it is, rather than as an empty host.
			pull, err := memory.PullStore(store, host, rawURL)
			if err != nil {
				return err
			}
			if g != nil && g.json {
				return showPullJSON(cmd, g, env.DataDir(), host, pull)
			}
			if raw {
				// The pull alone, machine-readable: the strategies with
				// their structural selectors, and no guide. The help
				// text promises this, and an agent that wants a
				// selector rather than prose has no other way to ask
				// for one.
				return printJSONRows(cmd, g, pull)
			}
			fmt.Fprintln(cmd.OutOrStdout(), memory.RenderPull(pull))
			printGuide(cmd, env.DataDir(), host)
			return nil
		},
	}
	cmd.Flags().BoolVar(&raw, "raw", false, "Print the pulled strategies as JSON instead of the rendered view")
	return cmd
}

// pullJSON is `bridge memory show --json`.
//
// --json is a persistent root flag, so every subcommand either honours it or
// silently ignores a flag the caller passed — and both browser-bridge skills
// name `bridge memory show <host> --json` as *the* way an agent pulls. An
// agent piping that command into a JSON parser was getting the human
// rendering instead.
//
// A host with nothing learned is a value here, not a failure: the skill says
// so explicitly — "no strategies for <host> is normal; continue without one" —
// and the human path keeps its exit code either way, so nothing that relied
// on it changes.
type pullJSON struct {
	Host      string            `json:"host"`
	Pull      memory.PullResult `json:"pull"`
	Guide     *string           `json:"guide"`
	GuidePath string            `json:"guidePath,omitempty"`
}

func showPullJSON(cmd *cobra.Command, g *globals, dataDir, host string, pull memory.PullResult) error {
	out := pullJSON{Host: host, Pull: pull}
	guide, gerr := memory.ReadGuide(dataDir, host)
	if gerr != nil {
		return fmt.Errorf("the guide for %s exists but will not read: %v", host, gerr)
	}
	if guide != "" {
		out.Guide = &guide
		out.GuidePath = memory.GuidePath(dataDir, host)
	}
	return printJSONRows(cmd, g, out)
}

// printGuide appends the human-curated site guide when one exists. The guide
// is the strategies' missing half — the semantics structural learning cannot
// hold (ADR-0028) — and show is the pull every recall path already makes, so
// the guide rides it (ADR-0033). A missing guide is the normal state and
// prints nothing; an unreadable one is a warning rather than a failure,
// because the strategies — the thing show exists for — were already printed.
func printGuide(cmd *cobra.Command, dir, host string) {
	guide, err := memory.ReadGuide(dir, host)
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: the guide for %s exists but will not read: %v\n", host, err)
		return
	}
	if guide == "" {
		return
	}
	fmt.Fprintf(cmd.OutOrStdout(), "\n[site guide] %s — %s (human-curated; where it disagrees with the live page, the page wins)\n",
		host, memory.GuidePath(dir, host))
	fmt.Fprintln(cmd.OutOrStdout(), guide)
}

func newMemoryHistoryCommand(g *globals) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "history <host>",
		Short: "Show the revision history of a host's strategies, newest first",
		Long: "Show why the store says what it says.\n\n" +
			"Every automatic update appends a card_revision record to the same stream the\n" +
			"observations live in, so this is the audit trail for the store itself: what\n" +
			"changed, when, and on what evidence.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			env, err := EnvFromOSEnv()
			if err != nil {
				return err
			}
			host := memory.Host(args[0])
			if host == "" {
				return fmt.Errorf("%q is not a host name", args[0])
			}
			// Read-only: history is an audit view and runs while the daemon is
			// live, so it must not take the writer lock or hold an append fd.
			stream := memory.OpenStreamRead(env.DataDir())
			revs, err := stream.Revisions(host, limit)
			if err != nil {
				return err
			}
			if g != nil && g.json {
				type row struct {
					Host     string   `json:"host"`
					Revision int      `json:"revision"`
					At       string   `json:"at"`
					Reason   string   `json:"reason"`
					Summary  string   `json:"summary"`
					Evidence []string `json:"evidence,omitempty"`
				}
				rows := make([]row, 0, len(revs))
				for _, r := range revs {
					rows = append(rows, row{host, r.Revision, memory.FormatMs(r.AtMs), r.Reason, r.Summary, r.Evidence})
				}
				return printJSONRows(cmd, g, rows)
			}
			if len(revs) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "No revisions recorded for %s\n", host)
				return nil
			}
			for _, r := range revs {
				fmt.Fprintf(cmd.OutOrStdout(), "rev %-4d %s  %-8s %s\n",
					r.Revision, memory.FormatMs(r.AtMs), r.Reason, r.Summary)
				if len(r.Evidence) > 0 {
					sort.Strings(r.Evidence)
					fmt.Fprintf(cmd.OutOrStdout(), "        evidence: %v\n", r.Evidence)
				}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "Maximum revisions to print")
	return cmd
}

func newMemoryRemoveCommand(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "rm <host>",
		Short: "Delete a host's strategies so the agent stops being told about that site",
		Long: "Delete a host's strategies. The recorded trace is left alone, so a later write\n" +
			"may rebuild them from those observations — delete is not a ban.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openStore()
			if err != nil {
				return err
			}
			host := memory.Host(args[0])
			if host == "" {
				return fmt.Errorf("%q is not a host name", args[0])
			}
			// Deliberately not a read first: a card that will not parse is
			// precisely the one worth deleting, and asking it to parse first
			// made the delete unavailable for the files that needed it.
			//
			// The existence check asks the store for the path rather than
			// re-deriving it as host+".json". The store escapes a host that
			// needs it (::1 is %3A%3A1, an underscore hostname is %5F), so the
			// concatenation named a file that does not exist for exactly the
			// hosts ADR-0032 newly admitted.
			if _, err := os.Stat(store.Path(host)); err != nil {
				if os.IsNotExist(err) {
					return fmt.Errorf("no strategies for %s (cards live in %s)", host, store.Dir())
				}
				return err
			}
			if err := store.Remove(host); err != nil {
				return err
			}
			if g != nil && g.json {
				return printJSONRows(cmd, g, map[string]any{"host": host, "removed": true})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed strategies for %s\n", host)
			return nil
		},
	}
}

// printJSONRows follows printData's --json convention: indented JSON on stdout,
// with the same error shape on failure.
func printJSONRows(cmd *cobra.Command, g *globals, rows any) error {
	data, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return fail(cmd, g, "command_failed", err.Error())
	}
	fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return nil
}

// looksLikeURL reports whether an argument names a url rather than a query.
//
// The second positional argument of `bridge memory search` is ambiguous on
// its own: it is the url the agent observed, or the text to search for. A url
// is recognisable by its scheme.
//
// A leading slash is not enough to make it a url: the pull reduces a url to a
// host and a path, and it needs the scheme to do that — so "/orders" is a
// query, and sending it as a url would be answered with "the url does not
// name an http page".
func looksLikeURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}
