# AGENTS.md

This file provides guidance to the AI agent when working with code in this repository.

For project structure, commands, architecture, and conventions, see [README.md](./README.md).

## Non-obvious constraints

Every constraint below is tagged with **where it is enforced** — the layer that
fails when the constraint is violated. The tag is the load-bearing part, not
decoration:

- `[enforced: <command or test path>]` — fully enforced. A violation fails
  loudly (type error, red test), so a one-line pointer here is enough and the
  reasoning can be dropped.
- `[enforced: partial — <covered> / <not covered>]` — half enforced. Both
  halves are spelled out under the constraint.
- `[enforced: none]` — a violation still compiles and still passes the suite.
  The reasoning and the counter-example are the entire value of this line.
- `[process]` — a process constraint. A violation is a decision, not a code
  state, so no machine can judge it. Keep the whole paragraph.

Convention: **every new or edited constraint must carry a tag.** If nothing
enforces it, write `[enforced: none]` — never leave the tag off, because a
missing tag reads as "somebody has this covered".

- **Package scope mismatch is intentional** `[enforced: none]`: apps use `@browser-bridge/*`, the shared package uses `@browser-bridge/shared`. Do not "fix" this.
  - not enforced: renaming both sides consistently is a green build — only a *broken* import fails `tsc --noEmit`, so nothing stops the rename itself.

- **No build step for workspace packages** `[enforced: none]`: `@browser-bridge/shared` ships raw `.ts` source. Do not add a build step.
  - not enforced: `packages/shared/package.json` points `main`/`exports` at `./src/*.ts`, but no test asserts that — adding a build step and repointing `exports` at `dist/` still passes `bun test`.

- **Go control plane (ADR-0012, ADR-0013)** `[enforced: none]`: `apps/bridge-core/` is a Go module (`go.mod`, `cmd/bridge`, `internal/`) — the control plane and CLI that replaced the deleted Bun/TS implementation. This is the state of `main`, not a side branch: the TS `apps/cli/`, `apps/websocket/`, `apps/local-proxy/` and the TS `apps/bridge-core/src/` are gone from the tree (git history only), and there is no second worktree to compare against. `cmd/bridge` (cobra) is the CLI, backed by `internal/ws` (WS client) and `internal/core` (envelope). The frozen reference for the wire contract is the golden-JSON fixture suite under `apps/bridge-core`, not a second implementation (ADR-0044).
  - not enforced: nothing asserts the deleted TS packages stay deleted, and "there is no second worktree" is not derivable from the tree at all — it exists only here.

- **Single binary (ADR-0013)** `[enforced: partial — a missing `cmd/bridge-core` fails the Go build / the "service is still called bridge-core" strings are not asserted]`: `cmd/bridge-core` is deleted; the control plane runs as the hidden `bridge serve` subcommand of the one `bridge` binary, spawned by the supervisor (`bridge service up --foreground`). The *service* keeps the bridge-core name (log/pidfile stems, status text).
  - not enforced: the log/pidfile stems and status text are plain string conventions; no test pins them, so a rename to "bridge" would pass silently.

- **`$BB_HOME` layout contract (ADR-0017)** `[enforced: partial — Go tests cover the data-dir contract / the directory mode and the installer side are not covered]`: `bin/`, `extension/`, `version` are install artifacts that upgrades overwrite; `data/` (mode 0700) is persistent data — pairing `config.json` today, audit trail and agent memory later — that upgrades and `bridge service uninstall` must never touch (only `uninstall --purge` removes it). The daemon migrates a pre-ADR-0017 root-level `config.json` into `data/` on startup; install.sh creates `data/` but never writes into it.
  - enforced: `internal/core/state_test.go:39,51,66,167` (config lives under `data/`, file mode `0600`, legacy root config migrated) and `internal/cli/service_test.go:793,827` (plain uninstall keeps `data/`, `--purge` wipes it) — both run under `go test`, so both are inside `bun run check`.
  - not enforced: the `data/` directory's own `0700` mode (implemented at `internal/core/state.go:116`, asserted nowhere), and "install.sh creates `data/` but never writes into it" — `install/tests/install.bats:506` covers that one, but BATS is **not** part of `bun run check` (see [Testing](#testing)).

- **Bridge-core merge (ADR-0011)** `[enforced: none]`: the pre-merge `apps/websocket/` and `apps/local-proxy/` are gone; both halves lived in `apps/bridge-core/` (TS, now deleted). The `@browser-bridge/websocket` package is gone — its `protocol` and `client` modules were in-tree under `apps/bridge-core/src/`, then vendored in `apps/cli/src/`, and are now deleted with it; the Go counterparts are `internal/core` (envelope) and `internal/ws` (client).
  - not enforced: this is history, not state. Keep the paragraph — it is the only record of where `protocol` and `client` went.

- **Extension tsconfig** `[enforced: tsc --noEmit]`: `apps/extension/tsconfig.json` sets `types: ["chrome"]` only — node-style globals are unavailable.

- **Extension Vite plugin** `[enforced: none]`: `apps/extension/vite.config.ts` flattens `sidepanel.html` / `settings.html` / `offscreen.html` and copies manifest.json in `closeBundle`. `src/content.ts` is a separate build (`vite.content.config.ts`) that must stay IIFE — Chrome's `content_scripts` has no `type: "module"`, so `dev` runs both watchers concurrently. See README for details.
  - not enforced: `vite.content.config.ts:23` sets `format: 'iife'`, but no test asserts the built artifact's shape — switching it to `es` keeps `bun run check` green and only breaks in Chrome at load time.

- **CLI entry** `[enforced: package.json scripts]`: `apps/bridge-core/cmd/bridge` (cobra) is the CLI. Root scripts drive it: `bun run cli` = `go -C apps/bridge-core run ./cmd/bridge`, `bun run build:cli` = `go build` to `dist/bridge`.

- **Command result contracts are typed** `[enforced: partial — tsc checks the handler side / the wire-level `unknown` is not checked]`: per-command `data` shapes live in `packages/shared/src/types.ts` (`CommandResultMap`). Extension handlers (`handleCommand`, `executeCommand`) are annotated against them, MCP tools read `data` through them, and test mocks must be constructed from them.
  - enforced: `tsc --noEmit` rejects a handler whose `data` does not match `CommandResultMap`.
  - not enforced: "`ResponsePayload.data` stays `unknown` at the wire level on purpose — do not bypass the contract types." Narrowing that field to a concrete type still compiles, so the *intent* needs this line.

- **Every shipped source file carries the copyright header** `[enforced: bun run check:license — scripts/check-license-headers.ts]`: each file that ships (extension `src/`, `packages/shared/src/`, `apps/bridge-core/`, `scripts/`, `install/`, `skills/`) starts with `Copyright (c) 2026 叫我Paul就好` and `SPDX-License-Identifier: MIT`. The MIT grant is conditional on the notice travelling with the code, so it is repeated per file rather than left in one root `LICENSE` file. The agent skills carry it as a footer instead, because `install.sh` ships them as standalone files onto user machines.
  - enforced: `bun run check:license` fails the build when a file loses either line — including when the copyright holder is altered — and it runs inside `bun run check`, so CI (`.github/workflows/base-check.yml`) enforces it.

- **Command metadata has one source, `packages/shared/src/commands.json` (ADR-0048)** `[enforced: partial — TS policy sets and extension batch predicates derive from it, and `internal/core/manifest_test.go` checks Go's landing/host-reporting tables against it / Go wire structs and both command switch statements are still hand-maintained]`: adding a command edits the manifest, wire shapes and the extension switch; the manifest test fails if the Go classification tables disagree, and `packages/shared/tests/commands.test.ts` covers manifest completeness and suffix invariants. The manifest does not generate Go code (ADR-0012 rejected codegen).
  - not enforced: nothing checks that a newly added `CommandType` has a corresponding execution switch branch in `command-executor.ts`/`content.ts`, or a wire struct in `core/wire.go`.

- **The bench harness is behind the `bench` build tag (ADR-0048)** `[enforced: partial — `internal/cli/benchcmd.go` and `benchcmd_test.go` are `//go:build bench` and `package.json` test passes `-tags bench` / nothing asserts the release build script omits the tag or that `cmd/bridge` deps exclude `internal/memory/bench`]`: a default build compiles `benchcmd_disabled.go`, whose `memory bench` stub returns the rebuild instruction; `go list -deps ./cmd/bridge` must not reach `internal/memory/bench`.
  - not enforced: the dependency check is a manual command (`go -C apps/bridge-core list -deps ./cmd/bridge | grep 'memory/bench'`), not part of `bun run check`.

- **Memory has one writer per data directory (ADR-0048)** `[enforced: partial — `writerlock_test.go` and `manager_test.go` cover the refusal, release on Close and read-beside-writer / a successful `go test` only exercises the unix flock path]`: `memory.New` takes an exclusive `flock` on `data/memory.lock` and returns `ErrWriterLocked` to a second Manager; `Close` and every failed-start path release it. Read surfaces use `memory.OpenStreamRead` (no lock, creates nothing, no append fd). `bridge memory learn` is refused with an explanatory error while the service owns the store; `bench record` only reads the trace.
  - not enforced: the non-flock fallback (`writerlock_other.go`) is compile-checked on non-unix platforms only if someone builds them; nothing asserts that new read commands never call `OpenStream` instead of `OpenStreamRead`.

- **A comment that restates the code is context nobody asked for** `[process]`: if the code already says what it does, do not write it again — comment the reason, the invariant, the trap or the decision, and keep it to a sentence or two. Every comment is read by every future reader and by every agent that loads the file, so a comment that only names the function is pure cost. Nothing enforces this, so it is a matter of judgement: the test is whether the comment still says something to a reader who cannot see the line.

- **ADRs are append-only: add a new file, never edit an existing one.** `[process]` An ADR records what was decided and why *at the time*, and that timestamp is the only thing that makes a decision log worth more than a wiki page — editing one in place destroys the record of what was believed and when, including the parts that turned out to be wrong, and those are the parts worth reading. So when something you learn contradicts, narrows or extends an existing ADR, write a **new** ADR in `docs/adr/` (next free number, zero-padded to four digits, kebab-case slug: `0023-example-thing.md`) that names the ADR it supersedes or amends. The forward pointer goes in the new file, because the old one cannot be edited to point forward. Where a supersession changes the shared vocabulary, say so in [CONTEXT.md](./CONTEXT.md) as well — that file is where "what is true now" is written down, and it is mutable precisely because an ADR is not.

- **ADRs record architecture decisions only** `[process]`: write an ADR for a cross-cutting or hard-to-reverse decision with a real architectural trade-off. Bug fixes, code-review findings, implementation-status updates, and fine-grained implementation details such as algorithms, rule tables and code-level design do not get an ADR. Keep those in the PR or commit, tests, `CONTEXT.md`, or a focused design document as appropriate. When implementation detail accompanies an architectural decision, keep the ADR focused on the decision, its rationale and its consequences; put the detail in the relevant implementation document.

## Extension UI design

- **Design docs are mandatory** `[enforced: none]`: any UI work in `apps/extension/` (sidepanel, settings, offscreen, content UI) must follow the two design-system specs in `docs/design/`: `liquid-bridge-glass.design.md` (dark mode, "Liquid Bridge Glass") and `liquid-glass-light.design.md` (light mode, "Liquid Glass Light"). They define the color tokens, typography scale, spacing, glassmorphism elevation tiers, and component specs. Do not introduce off-spec colors, fonts, or components.
  - not enforced: `apps/extension/tests/` has no CSS-token or hex-color assertion, so an off-spec color passes `bun run check` today.
- **Reference screens**: `docs/design/liquid-glass-extension-english.html` / `.jpg` (dark) and `docs/design/liquid-glass-extension-light.html` / `.png` (light) are the Stitch-generated reference implementations/screenshots for the extension panel — treat them as the visual ground truth when restyling existing UI.
- **UI stack**: the extension UI (sidepanel + settings) is React 19 + CSS Modules, mounted from `src/sidepanel.tsx` / `src/settings.tsx` under `src/ui/`. Shared design tokens live in `apps/extension/src/ui/tokens.css` (CSS custom properties, dark + light via `prefers-color-scheme`), governed by the two docs/design design.md specs above.

## Testing

- Use `bun run test` for the Bun unit/integration test suite.
- Use `bun run test:install` for the BATS installer tests (`install/tests/install.bats` — install.sh only; the service lifecycle moved into the Go binary and its BATS suite is gone). **BATS is not part of `bun run check`** — run it separately, and treat any constraint covered only by BATS as unenforced in the default gate (see the tags above).
- One umbrella for both toolchains: `bun run check` = lint (biome + gofmt check + `go vet` + golangci-lint) + `type-check` + `test` (bun test + `go test -race ./...`). `bun run fmt` fixes both (biome --write + gofmt -w). The Go contract suite (golden JSON fixtures, `tools/list` diff) runs as part of `go test` under `apps/bridge-core`.
- BATS tests spawn real subprocesses and may hang if background services are not detached cleanly.
- **BATS never touches real launchd or the production ports**: the suite exports test ports 3311-3313 (never 3001-3003), and `install.bats` installs a fake `launchctl` in `setup()` because the Go binary always walks the launchd path on macOS regardless of any fake `uname`.
- **If the BATS installer tests fail or hang twice in a row, stop using BATS and validate directly with bash.** Simulate `bridge service up` with fake binaries, confirm services bind to `127.0.0.1`, and verify external IPs cannot connect.

## Compiled binaries

On this branch the only runtime binary is Go: `bridge` (stateless CLI + `service` lifecycle + the hidden `serve` control-plane subcommand, ADR-0013). It is built with plain `go build` (see `bun run build:binaries` / `.github/scripts/build-binaries.sh`, which injects the package.json version via `-ldflags "-X main.version=..."`); the old `bun build --compile` fragility class (dynamic `import()` of optional peers like `xsschema` inside compiled binaries) is gone by construction — ADR-0012.

## Agent skills (optional)

A locally installed skill suite (`mattpocock/skills`, under `.agents/skills/`) reads its per-repo configuration from `docs/matt-skills-config/agents/`: `issue-tracker.md` (issues live in GitHub Issues, operated with `gh`), `triage-labels.md` (the triage label vocabulary) and `domain.md` (how to consume `GLOSSARY.md` and `docs/adr/`). Those files describe conventions for that suite only — if you do not have it installed, ignore this section; it does not affect how the project is built, tested or reviewed.

