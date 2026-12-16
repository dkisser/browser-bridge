# Local comparison: before and after the review cleanups

This note records what was actually measured locally for the changes in
[ADR-0048](./adr/0048-one-owner-per-concern.md), before and after the change. It
is a measurement log, not an end-to-end speedup claim: ADR-0045 already showed
the bridge is ~1% of an agent task's wall clock, and nothing here changes that.

- Baseline: commit `50f69b0` checked out in a separate worktree (`/tmp/bb-baseline`)
- Changed tree: the working tree that became this PR
- Machine: Apple M4 (arm64), macOS 27.0.1, Go 1.27.2, Bun 1.3.14
- Date: 2026-12-16

## Summary

| Area | Metric | Before | After | Change |
|---|---|---:|---:|---|
| DOM command (warm tab, 100 dispatches) | `tabs.get` calls | 100 | 0 | eliminated |
| DOM command (warm tab, 100 dispatches) | `ping` messages | 100 | 0 | eliminated |
| DOM command (warm tab, 100 dispatches) | command messages | 100 | 100 | unchanged |
| DOM command (warm tab, 100 dispatches) | total `sendMessage` calls | 200 | 100 | −50% |
| DOM command (cold tab, 1 dispatch) | `tabs.get` / `ping` / `executeScript` | 1 / 2 / 1 | 1 / 2 / 1 | unchanged |
| DOM command (cold tab, 1 dispatch) | command messages | 1 | 2 | +1 failed optimistic send |
| Policy reads (1,000 `getPolicyState()` calls) | `storage.local.get` calls | 1,000 | 1 | −99.9% |
| Go trace: `RecordCommand` + `RecordResult` (2,000 pairs) | median ns/op | 5,973 | 840 | 7.1× lower on the dispatch path |
| Go trace: `RecordCommand` + `RecordResult` | allocations/op | 28 | 17 | −39% |
| Go trace: `RecordCommand` + `RecordResult` | bytes/op | 2,644 | 1,478 | −44% |
| Default `bridge` build | dependency packages | 251 | 250 | −1 |
| Default `bridge` build | `internal/memory/bench` reachable | yes | no | removed from production graph |
| Default `bridge` build | binary size | 18,431,842 B | 18,276,322 B | −155,520 B (−0.84%) |
| Extension service worker | `background.ts` lines | 1,528 | 419 | −72.6% (split into 4 modules) |

## How each number was obtained

### 1. Content-script dispatch (`content-bridge.ts`)

A temporary Bun test stubbed `chrome.tabs.get`, `chrome.tabs.sendMessage` and
`chrome.scripting.executeScript` and counted calls while dispatching the same
`gettext` command 100 times. Two scenarios were measured:

- **Warm tab** (content script already listening): baseline ran
  `ensureContentScript` before every send, paying `tabs.get` + `ping` on every
  command. After the optimistic-send change it sends the command directly and
  only ensures when Chrome rejects with "Receiving end does not exist".
- **Cold tab** (content script not yet injected): baseline pre-ensured once and
  then sent the command (1 command send). After the change the first optimistic
  send fails with "Receiving end does not exist", which proves nothing was
  delivered, so it ensures, injects, and retries once (2 command sends). The
  cold path trades one extra failed send for eliminating two successful round
  trips on every warm command — the common case.

These are API call counts, not Chrome IPC latency measurements; the saved cost
per warm command is one `tabs.get` and one `ping` round trip.

### 2. Policy state reads (`policy-state.ts`)

A temporary Bun test stubbed `chrome.storage.local.get` with a counter and
called `getPolicyState()` 1,000 times sequentially:

- Before: 1,000 storage reads (every call went to storage).
- After: 1 read (the module-level cache is populated once; invalidation is
  wired to `chrome.storage.onChanged` for cross-context changes).

### 3. Go trace recording (`internal/memory`)

The same temporary benchmark was run in both worktrees:

```go
func BenchmarkCommandResultPair(b *testing.B) {
	m, _ := New(Options{DataDir: b.TempDir(), BrowserID: "bench"})
	// for i := 0; i < b.N; i++ { RecordCommand(...); RecordResult(...) }
}
```

Command: `go test -run '^$' -bench '^BenchmarkCommandResultPair$' -benchtime=2000x -count=5 -benchmem ./internal/memory`
on a temporary directory (APFS). Five samples per side:

- Before (synchronous append): 5266, 5580, 5973, 6871, 8611 ns/op → median 5,973 ns/op
- After (bounded async queue): 769.8, 827.0, 840.2, 1010, 1300 ns/op → median 840 ns/op

The "after" figure is the cost of the call path returning to the router. The
disk write still happens on the queue's single writer goroutine, and read-side
operations (`Stream()`, `LearnNow`, rotation, `LastPageDigest`, `Close`) flush
the queue via a barrier. The queue holds 4,096 records; the 2,000-iteration
benchmark submits 4,000 records, within the bound. A full queue drops trace
records and logs it, by design — the learning signal is optional and must not
delay a browser command.

### 4. Bench harness and default binary

Commands run on both trees:

```bash
go -C apps/bridge-core build -o /tmp/bb-bin ./cmd/bridge
go -C apps/bridge-core list -deps ./cmd/bridge | wc -l
go -C apps/bridge-core list -deps ./cmd/bridge | grep -c 'memory/bench'
```

- Before: 251 packages, `memory/bench` present, binary 18,431,842 B;
  `bridge memory bench --help` works in the default build.
- After: 250 packages, `memory/bench` absent, binary 18,276,322 B; the default
  build's `bridge memory bench run` prints the rebuild-with-`-tags bench`
  instruction. The size delta is small (~0.84%) because the bench package
  shares nearly all its dependencies with `internal/memory`; the architectural
  win is the dependency graph, not the bytes.

### 5. Module split

`wc -l` on the extension sources:

- Before: `apps/extension/src/background.ts` 1,528 lines.
- After: `background.ts` 419 + `command-dispatch.ts` 236 +
  `command-executor.ts` 532 + `batch-executor.ts` 349 + `command-errors.ts` 17
  = 1,553 lines. The service worker is now a composition root; the remainder is
  total-neutral and split by domain.

### 6. Selector failure path (`content.ts`)

This one is **not** wall-clock measured: the repo has no DOM runtime or
headless-browser harness in its local test stack (`bun test` runs against
hand-written stubs), and adding one just for this note would be a new
dependency. What changed can still be stated precisely from the code:

- `querySelectorByText` used to read `el.textContent` on every element in a
  `SHOW_ELEMENT` walk (subtree concatenation per element → O(N·depth)); it now
  walks `SHOW_TEXT` nodes, checks the nearest ancestor's trimmed `textContent`
  equality, and keeps the original element walk only as the fallback for text
  split across child nodes (e.g. `Save <span>change</span>`).
- `textContainerCandidates` used to call `innerText` on every addressable
  `main/article/[role=main]/section/div` on a selector miss (forcing layout
  per candidate); it now calls `innerText` zero times and computes a memoized
  structural subtree text length instead. The character counts are therefore
  structural approximations (hidden text still counts), not layout
  measurements — the doc comment and tests state this explicitly.

## Test verification

Run on the changed tree:

- `bun test`: 396 pass / 0 fail (35 files)
- `go -C apps/bridge-core test -race -count=1 -tags bench ./...`: all packages pass
- `npx tsc --noEmit`: pass
- `npx biome check .`: pass (122 files)
- `bun run check:license`: 191/191 files carry the notice
- `gofmt -l apps/bridge-core`: no output; `go -C apps/bridge-core vet ./...`: pass
- `bun run check`: blocked at `golangci-lint run` because `golangci-lint` is not
  installed on this machine (exit 127); all other lint stages pass when run
  individually.

## Caveats

- In-process stubs measure API call counts, not real Chrome scheduling/wake-up
  latency. They show rounds-trip elimination, not a guaranteed wall-clock ratio.
- The Go benchmark measures the call path with a warm filesystem cache and a
  small number of records; it is a comparison between synchronous disk append
  and bounded-queue enqueue on this machine, not a production percentile.
- The selector change is verified by unit tests and code review, not benchmarked
  locally (no DOM harness). Its value is removing quadratic subtree reads and
  per-candidate layout reads on the error path.
