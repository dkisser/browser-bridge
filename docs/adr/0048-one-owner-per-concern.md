# One owner per concern: a command manifest, split extension modules, a single memory writer, and no second writers on hot paths

ADR-0045 fixed the unit of optimization: the bridge is ~1% of an agent task, and the remaining order-of-magnitude gain is fewer agent turns, not milliseconds. Reviewing the design against that framing turned up no honest 100× latency target, but it did find places where one fact has several owners, where an optional subsystem sits synchronously on the core path, and where the extension pays for work it does not need. This ADR records the structural and local-performance corrections made after that review. None of them is presented as an end-to-end speedup; the performance items remove p90 spikes and per-command IPC, and the structural items remove whole classes of drift.

**Decision:**

## 1. The command list has one owner — `packages/shared/src/commands.json`

Every command's metadata (safety level, page-context, readonly, executor, whether it is navigation/landing/host-reporting, whether it is forbidden in a batch, whether its target is in params) lives in one JSON file. TypeScript reads it at build/type time through `packages/shared/src/commands.ts` (`COMMAND_MANIFEST`, `commandMeta`, `commandsWhere`, `commandsAtSafety`, `isDomCommand`, `isNavigationCommand`, `isBatchForbidden`, `isTargetInParams`); `COMMAND_TYPES` and `CommandType` are derived from it, the policy arrays in `policy.ts` are derived from the manifest instead of hand-maintained lists, and the extension batch executor uses the shared predicates instead of its own arrays. The Go control plane cross-checks its `IsLandingCommand` / `IsHostReportingCommand` tables against the same file in `apps/bridge-core/internal/core/manifest_test.go`.

The manifest deliberately does **not** generate Go wire structs or extension switch cases. ADR-0012 rejected an IDL/codegen dependency, and "shared ships raw TypeScript with no build step" still holds; a checked-in JSON plus a test is the part that turns classification drift from "a test catches it eventually" into "there is nothing to drift". Adding a command still touches the wire structs and both execution switches, and the manifest test fails if those additions forget to classify it.

## 2. `background.ts` is a composition root, not a domain module

The service worker file went from ~1,528 lines to ~419. It now owns only offscreen-document lifecycle, extension-context checks, message routing (`ws_command`, policy ops, status, ping, connect, open-options), tab-closed/downloads/reminder listeners, and start-up/registration. The domains live in their own modules:

- `command-errors.ts` — `PolicyDeniedError`.
- `command-dispatch.ts` — the bound `dispatchToContentScript`, `assertTakeoverUnchanged`, `applyPolicyGate`, `sendToContentScript`, `preflightSelector`.
- `command-executor.ts` — `executeCommand` and the navigation/wait helpers.
- `batch-executor.ts` — batch constants, policy checks, and `executeBatch`.

Splitting it was a prerequisite for the policy and dispatch changes below: the gate, the executor and the batch scheduler had to be independently callable before their shared behavior could be changed safely.

## 3. The bench harness is behind the `bench` build tag

`bench` measures the memory feature; it is not part of the bridge's domain and should not be compiled into the binary users run. `benchcmd.go` and its tests carry `//go:build bench`; a default build compiles `benchcmd_disabled.go`, where `bridge memory bench` exists as a stub that explains how to rebuild with `-tags bench`. `go list -deps ./cmd/bridge` no longer reaches `internal/memory/bench`. The root `test` script passes `-tags bench` so the harness tests still run in the default gate; the release build script deliberately does not.

## 4. Memory has one writer per data directory

ADR-0036 already found that the stream had "two owners" and solved it with an `Options.OwnsRotation` flag every second writer had to respect: `bridge memory learn` and `bench record` constructed a second `Manager` over the live directory, re-read the cursor before every pass, and were trusted not to rotate. This ADR removes the collision instead of managing it.

- A `Manager` takes an exclusive `flock` on `$BB_HOME/data/memory.lock` for its whole life (`writerlock.go`); a second manager gets `ErrWriterLocked` before it opens or creates anything. `Options.OwnsRotation` and the `ownsStream` branch are gone: the one live Manager always owns rotation, at start-up and after each learn pass. Release happens in `Close` and on every failed start-up path, so a failed open cannot disable memory permanently.
- Read surfaces do not take the lock and do not hold an append handle. `memory.OpenStreamRead` returns a reader backed only by the paths (active stream plus retained generation), creating nothing; `memory history`, `show --resolve`'s last-page scan and `bench record`'s trace window use it. A read beside a live daemon works and leaves no empty `stream.jsonl` behind.
- `bridge memory learn` is still the synchronous CLI pass, but it needs the service stopped: while the daemon runs, the command reports that the service owns the store and learns after idle. `bench record` no longer constructs a `Manager` at all — it only reads the trace.

## 5. Trace writes leave the command path through a bounded queue

The `Manager` appends trace records from a single writer goroutine fed by a bounded channel (4,096 items). `RecordCommand`, `RecordResult`, `recordShown` and `noteShown` enqueue without blocking; a full queue drops the trace record and logs it sparingly (the learning signal is optional, the browser command is not). Ordering is preserved, and every reader inside the process (`Stream()`, `LearnNow`, the learn loop, rotation, `LastPageDigest`, `Close`) waits on a barrier so it never races a still-buffered record. `Close` drains the queue before closing the stream and releasing the writer lock.

This is the option ADR-0045 mentions in its "considered options" and rejects **as a performance claim**. It is adopted here for a different reason: the learning subsystem's own contract says it must never affect a command, yet a slow disk or snapshot digest used to block the response it was only observing.

## 6. Selector matching and text-container ranking stop paying quadratic/layout costs

- `querySelectorByText` takes a fast path over `SHOW_TEXT` text nodes, checking each node's ancestor chain and accepting a candidate only when its `textContent.trim()` equals the requested text; the original `SHOW_ELEMENT` scan remains as a fallback for text split across child nodes (e.g. `Save <span>change</span>`). Exact-match verification is what keeps the fast path from returning an ancestor that merely contains the text.
- `textContainerCandidates` ranks containers by a memoized subtree text length (`subtreeTextLength` over the element tree, skipping non-content tags) instead of reading `innerText` per candidate. That is a structural text-length approximation, not a rendered-text measurement — it does not force style/layout, which is the point.

## 7. The content script is dispatched optimistically; only a proven-undelivered error retries

`dispatchToContentScript` sends to the tab first and runs `ensureContentScript` only if delivery failed because no receiver exists (`isReceivingEndError`). A response that carries `status: "error"` or an undefined payload throws `ContentScriptResponseError` and is never retried: the message reached the script, so retrying a `click` or `type` could duplicate a side effect. Other transport failures trigger classification through `ensureContentScript` (to surface `tab_not_found`/`restricted_page`) but are rethrown without a resend. The `skipEnsure` option remains for callers that still want a pre-check, but the hot path no longer pays `tabs.get` + ping on every single DOM command.

## 8. Policy state is cached in memory and invalidated by `storage.onChanged`

`policy-state.ts` holds a module-level `PolicyState` cache with `getPolicyState()`. `updatePolicyState` and `decideWithState` refresh it after a write; a `chrome.storage.onChanged` listener registered inside the module invalidates it when `policyState` changes in `local`, so every extension context (side panel as well as the service worker) sees the invalidation. Test storage stubs extend `Map` so direct writes still invalidate the cache. The storage read is no longer paid per command behind the serialized queue.

## Considered Options

- **Generate Go structs or TS switches from a schema/IDL**: rejected — it reopens ADR-0012's codegen rejection and breaks the "shared ships raw TS, no build step" constraint. A checked-in manifest exercised by tests gets the drift coverage without a generator.
- **Add an IPC command so `bridge memory learn` asks the running daemon to learn now**: rejected for this round. The wire contract is frozen by golden fixtures, and the daemon already learns after idle; refusing the second writer with a clear message is smaller and cannot deadlock with a busy service worker. It remains an additive option later if a real need appears.
- **Let a second Manager open read-write but refuse rotation (keep `OwnsRotation`)**: rejected — that was ADR-0036's patch, and it left cursor races and rotation visibility as things every future writer had to remember. One writer is simpler to reason about.
- **Use `bench record`'s own trace scan without a read-only stream type and keep opening `OpenStream`**: rejected — the append-mode open creates the stream and holds a write descriptor on a directory the daemon owns; a read path must not do either.
- **Make the manifest generate the policy arrays in Go too**: not needed — the Go side has only two classification tables and one test pins both directions against the JSON; adding a generator there would add a build step to a package that has neither codegen nor schema dependencies.

## Consequences

- ADR-0036's ownership/rotation rule is superseded in its mechanism (not in its goal): there is no longer a non-owning second Manager, and `bridge memory learn` must be run with the service stopped. ADR-0045's "make trace writes asynchronous" rejection is narrowed to a performance claim; the queue is adopted as decoupling, not as latency.
- `bridge memory bench` requires a `-tags bench` build; the release binary's stub says so. `bun run test` builds with the tag, `bun run build:cli` does not.
- Read-only memory commands (`list`, `show`, `history`, `show --resolve`) no longer create `stream.jsonl` and never contend with the daemon's lock; `memory rm` still edits the card file directly, which the store's mtime revalidation (ADR-0021/ADR-0031) already supports.
- The extension's policy cache is process-local state with an explicit cross-context invalidation listener; tests that write `chrome.storage.local` directly must use the shared storage stub (or call `invalidatePolicyCache`) so the cache does not hide the write.
- The selector fast path returns a text node's nearest matching ancestor only when its trimmed `textContent` equals the query; anything else falls through to the slower exact scan, so behavior on split-node text is unchanged.
