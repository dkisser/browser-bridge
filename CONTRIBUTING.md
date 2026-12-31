# Contributing

Contributions are welcome. The [Roadmap](ROADMAP.md) explains current priorities;
[CONTEXT.md](CONTEXT.md) and the code describe current behavior. Architectural
history lives in [docs/adr/](docs/adr/README.md).

## Start with an Issue

Search [existing Issues](https://github.com/dkisser/browser-bridge/issues)
first. Use 👍 on an existing request to show interest instead of adding a `+1`
comment.

- For incorrect behavior, open a
  [bug report](https://github.com/dkisser/browser-bridge/issues/new?template=bug_report.yml)
  with reproduction steps and version information.
- For a new capability or externally visible behavior change, open a
  [feature request](https://github.com/dkisser/browser-bridge/issues/new?template=feature_request.yml).
  Start with the user problem, desired outcome and success criteria rather than a
  preferred implementation.
- Small documentation fixes, tests and clearly scoped bug fixes can go directly
  to a pull request.

New requests start with `needs-triage`. Maintainers may ask for more information,
decline work that does not fit the project, accept it for later, or mark it ready
with `ready-for-agent` or `ready-for-human`. Acceptance does not assign a release;
only a version Milestone communicates the current target.

## Pick up work

`help wanted` marks work where external help is welcome. `good first issue`
marks a suitable first contribution. Comment before starting so others know the
work is taken. If an Issue already has an assignee or a version Milestone,
coordinate with the assignee first.

A feature Issue should have:

- a concrete user problem and desired outcome;
- goals and explicit non-goals;
- three to six testable acceptance conditions;
- links to relevant design documents, ADRs or experiments.

A proposal can remain unscheduled until somebody is available to own it. Offering
to implement or champion a proposal is useful, but a large implementation should
wait until its scope is accepted.

## Develop locally

Use the repository-pinned Bun through `./scripts/bun.sh`. The control plane and
CLI use Go; the extension uses TypeScript, React and Vite.

```bash
./scripts/bun.sh install

# Start the control plane
./scripts/bun.sh run dev:core

# In another terminal, build the extension
./scripts/bun.sh run dev:extension

# Run the CLI
./scripts/bun.sh run cli
```

Load `apps/extension/dist/` as an unpacked Chrome extension. See
[README.md](README.md) for the user-facing architecture and
command examples.

## Design and documentation

Discuss significant changes before implementing them. A change that crosses the
Go control plane, TypeScript extension and wire contract, alters authorization
semantics, or introduces a persistent format usually needs a design discussion.

Once a cross-cutting or hard-to-reverse architectural decision is made, add a new
ADR. Existing ADRs are append-only historical records; refinements and reversals
get a new ADR that names the earlier one. Update `CONTEXT.md` when current
terminology or behavior changes. Implementation details belong in code, tests,
Issues or focused design documents.

Extension UI work must follow the dark and light design-system specifications in
[`docs/design/`](docs/design/).

## Verify a change

Run the full project gate before submitting:

```bash
./scripts/bun.sh run check
```

This runs Biome, Go formatting and vetting, golangci-lint, TypeScript checking,
license-header checks, Bun tests and Go tests. When changing `install.sh`, also
run the installer suite:

```bash
./scripts/bun.sh run test:install
```

Update user and developer documentation with behavior changes. Link the relevant
Issue from the pull request and describe how the acceptance conditions were
verified.

## Copyright and license

Every shipped source file must begin with the copyright and SPDX license lines
required by `scripts/check-license-headers.ts`. Agent skills carry the notice as a
footer because they are installed as standalone files. Contributions are licensed
under the project's [MIT License](LICENSE).
