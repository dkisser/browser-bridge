# Architecture decision records

An ADR records what was decided and why **at the time**. That timestamp is the
only thing that makes a decision log worth more than a wiki page, so ADRs here are
append-only: a decision that is contradicted, narrowed or extended is recorded in a
*new* file, never by editing the old one. Editing in place destroys the record of
what was believed and when — including the parts that turned out to be wrong, which
are the parts worth reading.

That rule leaves one gap. An ADR that cannot be edited also cannot be edited to
point forward, so "this one has been amended" has nowhere to live inside the old
file. These tables are that place. `CONTEXT.md` is the other: it is mutable, and it
records what is true *now*.

## The self-learning run (0017–0037)

The most recent decision chain, and the one with amendments. An ADR listed in the
**Amends** column is not wrong — it was right about what it decided, and a later
ADR records what changed since. Read the chain, not just the newest file.

| # | Decision | Amends |
|---|----------|--------|
| [0017](./0017-bb-home-data-directory.md) | `$BB_HOME` gets a `data/` directory for persistent data | superseded in part by [0021](./0021-hand-written-file-store.md) (the `(SQLite)` parenthetical) |
| [0018](./0018-structural-trace.md) | The Trace is structural: no page text, no typed input | [0023](./0023-a-card-carries-no-handles.md), [0025](./0025-what-the-baseline-taught.md), [0030](./0030-the-boundary-as-implemented.md) |
| [0019](./0019-in-band-site-card-injection.md) | Site knowledge is injected in-band, on the result path | [0024](./0024-site-card-as-implemented.md), [0025](./0025-what-the-baseline-taught.md), [0027](./0027-the-cli-recalls-by-pull.md), [0031](./0031-the-endpoint-is-untrusted.md) |
| [0020](./0020-single-typed-stream.md) | One typed append-only stream; cards, diffs and the audit view are projections | |
| [0021](./0021-hand-written-file-store.md) | Memory is hand-written files, not a database | 0017 |
| [0022](./0022-optional-model-call-for-compression.md) | The model call is optional, compresses only, and needs no SDK | [0031](./0031-the-endpoint-is-untrusted.md) |
| [0023](./0023-a-card-carries-no-handles.md) | A card carries predicates, never handles | 0018's ref-as-evidence, in the card's case; 0019 |
| [0024](./0024-site-card-as-implemented.md) | The site card as built: two halves, in-process, MCP-only | 0019 |
| [0025](./0025-what-the-baseline-taught.md) | What the baseline tightened: the record's boundary, and what a card is for | 0018, 0019, [0030](./0030-the-boundary-as-implemented.md) |
| [0026](./0026-show-a-cards-refs-offline.md) | A card's refs may be shown offline, but only labelled as offline | 0024, [0027](./0027-the-cli-recalls-by-pull.md) |
| [0027](./0027-the-cli-recalls-by-pull.md) | The CLI recalls by pull — a mandated skill step, not a tool | |
| [0028](./0028-guides-and-routines.md) | Curated guides and routines live beside the card | [0033](./0033-the-guides-read-path-rides-the-cards-pull.md), [0077](./0077-task-reuse-belongs-in-agent-skills.md) |
| [0029](./0029-crystallization-starts-as-cli-scripts.md) | Crystallization starts as CLI scripts; no execution runtime yet | [0077](./0077-task-reuse-belongs-in-agent-skills.md) |
| [0030](./0030-the-boundary-as-implemented.md) | The boundary as implemented: codes pass through, prose is classified, href is reduced | 0018, 0025 |
| [0031](./0031-the-endpoint-is-untrusted.md) | The endpoint is untrusted, and a card has to be removable | [0030](./0030-the-boundary-as-implemented.md), 0022, 0019 |
| [0032](./0032-the-stream-turns-over.md) | The stream turns over, and localhost is a site | 0020, [0019](./0019-in-band-site-card-injection.md), [0025](./0025-what-the-baseline-taught.md) |
| [0033](./0033-the-guides-read-path-rides-the-cards-pull.md) | The guide's read path rides the card's pull | [0028](./0028-guides-and-routines.md), [0034](./0034-the-landing-announces-a-guide-with-a-pointer.md) |
| [0034](./0034-the-landing-announces-a-guide-with-a-pointer.md) | The landing announces a guide with a pointer, never the prose | [0033](./0033-the-guides-read-path-rides-the-cards-pull.md) |
| [0035](./0035-the-card-is-a-claim-about-a-site.md) | The card is a claim about a site, and a transport error is not one | [0030](./0030-the-boundary-as-implemented.md), [0018](./0018-structural-trace.md) |
| [0036](./0036-the-ceiling-that-never-fired.md) | The ceiling never fired, and the rotation had two owners | [0032](./0032-the-stream-turns-over.md), [0020](./0020-single-typed-stream.md) |
| [0037](./0037-a-marker-must-be-doing-selector-work.md) | A selector marker must be doing selector work | [0030](./0030-the-boundary-as-implemented.md), [0025](./0025-what-the-baseline-taught.md) |

## After the self-learning run (0038+)

| # | Decision | Amends |
|---|----------|--------|
| [0038](./0038-the-mode-moves-the-threshold-not-the-boundary.md) | The mode moves the threshold, not the boundary | [0007](./0007-working-scope-not-per-command-tiers.md) |
| [0039](./0039-the-memory-pull-crosses-to-mcp.md) | The memory pull crosses to MCP, as a mandated step and not a choice | 0019, 0024, [0027](./0027-the-cli-recalls-by-pull.md) |
| [0040](./0040-dismissal-is-a-stance-the-agent-can-read.md) | Dismissal is a stance the agent can read | 0038, 0022 |
| [0041](./0041-the-skills-tarball-is-fetched-once.md) | The skills tarball is fetched once, not once per target | 0015 |
| [0042](./0042-a-tapered-sweep-with-a-spectrum-fill.md) | The logo is a tapered sweep with a spectrum fill; icons ship one PNG per size | |
| [0043](./0043-one-mark-two-grounds.md) | One mark, two grounds: a light and a dark asset family, same colours | 0042 |
| [0044](./0044-the-go-implementation-is-the-only-one.md) | The Go implementation is the only one; the fixtures are the frozen reference | [0012](./0012-control-plane-and-cli-in-go.md) — the rewrite transition is closed |
| [0045](./0045-a-batch-is-one-round-trip.md) | A batch is one round trip: N ordered commands, one budget, one response | |
| [0046](./0046-approval-reminders-lead-to-the-side-panel.md) | Opt-in desktop reminders lead to Approvals in the side panel ([interaction design](../design/approval-reminders.md)) | [0010](./0010-side-panel-replaces-popup.md), [0040](./0040-dismissal-is-a-stance-the-agent-can-read.md) |
| [0047](./0047-side-panel-defaults-and-approval-counts.md) | Route downloads-only opens to Downloads and show one combined approval total on the desktop | [0010](./0010-side-panel-replaces-popup.md), [0046](./0046-approval-reminders-lead-to-the-side-panel.md) |
| [0048](./0048-one-owner-per-concern.md) | One owner per concern: command manifest, split extension modules, single memory writer, no second writers on hot paths | [0036](./0036-the-ceiling-that-never-fired.md) (rotation ownership superseded by the writer lock), [0045](./0045-a-batch-is-one-round-trip.md) (async trace adopted for decoupling, not latency) |

## Document identity and knowledge reuse

| ADR | Decision | Amends |
| --- | --- | --- |
| [0049](./0049-snapshot-ref-identity.md) | Snapshot Ref identity | |
| [0050](./0050-document-bound-dom-commands.md) | Bind DOM commands to the observed document | 0049 |
| [0051](./0051-agent-feedback-for-site-knowledge.md) | Let agents propose site knowledge | 0018 |
| [0052](./0052-evidence-for-site-knowledge.md) | Validate knowledge during ordinary use | 0051 |
| [0053](./0053-task-scoped-memory-feedback.md) | Classify semantic feedback | 0052 |
| [0054](./0054-recall-scoped-validation.md) | Replace task identity with recall-scoped validation | 0052, 0053 |
| [0055](./0055-recall-read-only-strategies.md) | Reuse read-only strategies through existing commands | 0054 |
| [0056](./0056-two-stage-site-knowledge-recall.md) | Narrow recommendations on landing and refine them on observation | 0019, 0055 |
| [0057](./0057-extend-site-cards-incrementally.md) | Add read-only strategies to existing site cards | 0024, 0055 |
| [0058](./0058-one-feedback-interface.md) | Share feedback between discovery and validation | 0057 |
| [0059](./0059-operation-id-for-feedback.md) | Link feedback to a single operation | 0058 |
| [0060](./0060-visible-feedback-and-recall-scope.md) | Expose learning metadata by default and scope validation | 0054, 0059 |
| [0061](./0061-auto-snapshot.md) | Resolve verified read strategies before building a tree | 0056, 0060 |
| [0062](./0062-explicit-learning-eligibility-and-feedback-errors.md) | Expose read learning eligibility and distinguish feedback errors | 0059, 0060 |
| [0063](./0063-purpose-and-role-admission-rules.md) | Admit standard ARIA roles and sentence punctuation in site knowledge | 0055, 0058 |
| [0064](./0064-snapshot-observes-and-memory-is-pulled.md) | Snapshot observes; memory is pulled, as view-level read strategies | supersedes 0019, 0024, 0056, 0057, 0061; amends 0022, 0025, 0026, 0034, 0060 |
| [0065](./0065-tighten-the-purpose-and-role-admission-rules.md) | Tighten the purpose and role admission rules | 0062, 0063 |

## Observation, verification and measurement (0066+)

| ADR | Decision | Amends |
| --- | --- | --- |
| [0066](./0066-the-default-snapshot-carries-a-table-skeleton.md) | The default snapshot carries a table skeleton | 0001, 0002, 0064 |
| [0067](./0067-verify-after-acting-in-the-same-round-trip.md) | Verify after acting, in the same round trip | 0049, 0050, 0064 |
| [0068](./0068-a-failure-run-is-the-unit-we-can-measure.md) | A failure run is the unit we can measure | 0054, 0020, 0048 |
| [0069](./0069-the-first-table-skeleton-and-post-action-facts.md) | The first version of the table skeleton and post-action facts | 0066, 0067 |

## Authorization, host visibility and command metadata (0070+)

| # | Decision | Amends |
|---|----------|--------|
| [0070](./0070-an-origin-grant-is-a-read-and-a-write.md) | An origin grant is a read and a write | [0007](./0007-working-scope-not-per-command-tiers.md), [0038](./0038-the-mode-moves-the-threshold-not-the-boundary.md) |
| [0071](./0071-a-screenshot-photographs-an-agent-tab.md) | A screenshot photographs an agent tab, and selects it first | [0007](./0007-working-scope-not-per-command-tiers.md) |
| [0072](./0072-a-dismissal-is-a-revocable-stance.md) | A dismissal is a revocable stance, on every card | [0040](./0040-dismissal-is-a-stance-the-agent-can-read.md) |
| [0073](./0073-a-one-shot-grant-is-consumed-on-success.md) | A one-shot grant is consumed on success | [0007](./0007-working-scope-not-per-command-tiers.md) |
| [0074](./0074-the-host-can-see-read-only-and-grants.md) | The host can see what is read-only and what is granted | |
| [0075](./0075-the-batch-table-is-pinned-to-the-manifest.md) | The batch table is pinned to the manifest | [0048](./0048-one-owner-per-concern.md) |
| [0076](./0076-the-authorization-decisions-shipped-as-decided.md) | The authorization decisions shipped as decided | [0070](./0070-an-origin-grant-is-a-read-and-a-write.md), [0071](./0071-a-screenshot-photographs-an-agent-tab.md), [0072](./0072-a-dismissal-is-a-revocable-stance.md), [0073](./0073-a-one-shot-grant-is-consumed-on-success.md), [0074](./0074-the-host-can-see-read-only-and-grants.md) |

## Task reuse and product scope (0077+)

| # | Decision | Amends |
|---|----------|--------|
| [0077](./0077-task-reuse-belongs-in-agent-skills.md) | Task reuse belongs in agent skills | [0028](./0028-guides-and-routines.md), [0029](./0029-crystallization-starts-as-cli-scripts.md) |

## The foundations (0001–0016)

0001–0011 record the Bun/TypeScript era. Most of their *decisions* still stand;
the *implementation* they describe was replaced wholesale by
[0012](./0012-control-plane-and-cli-in-go.md) and
[0013](./0013-single-bridge-binary.md), so none of them describes code that
exists today. Read them for the reasons, not for the layout. 0012 and 0013 are
the rewrite itself, and
[0044](./0044-the-go-implementation-is-the-only-one.md) closes the transition
they opened.

| # | Decision | Amends |
|---|----------|--------|
| [0001](./0001-snapshot-pseudo-tree.md) | Snapshot: hand-rolled DOM pseudo-tree as the page representation | |
| [0002](./0002-interactive-default-filter.md) | Snapshot: interactive filter as the default | |
| [0003](./0003-discovery-guidance-in-tool-descriptions.md) | Discovery guidance lives in MCP tool descriptions | |
| [0004](./0004-page-text-rendered-plain-text.md) | Page text stays rendered plain text; HTML→Markdown conversion, if ever built, lives extension-side | |
| [0005](./0005-service-namespace-launchd-supervision.md) | Service lifecycle lives in `bridge service`, supervised by one LaunchAgent | |
| [0006](./0006-security-enforcement-in-extension.md) | Security enforcement lives in the extension | |
| [0007](./0007-working-scope-not-per-command-tiers.md) | Working scope, not per-command tiers | refined by [0038](./0038-the-mode-moves-the-threshold-not-the-boundary.md) |
| [0008](./0008-fail-closed-non-blocking-denial.md) | Denials are fail-closed and non-blocking | |
| [0009](./0009-control-plane-stays-off-cdp.md) | The control plane stays off `chrome.debugger` | |
| [0010](./0010-side-panel-replaces-popup.md) | The human surface moves from popup to side panel | |
| [0011](./0011-bridge-core-merges-ws-server-and-local-proxy.md) | Merge `ws-server` and `local-proxy` into a single `bridge-core` process | implementation replaced by [0012](./0012-control-plane-and-cli-in-go.md); the one-process decision stands |
| [0012](./0012-control-plane-and-cli-in-go.md) | Reimplement the control plane and CLI in Go | [0011](./0011-bridge-core-merges-ws-server-and-local-proxy.md); transition closed by [0044](./0044-the-go-implementation-is-the-only-one.md) |
| [0013](./0013-single-bridge-binary.md) | Merge `bridge-core` into `bridge` as a hidden `serve` subcommand | [0012](./0012-control-plane-and-cli-in-go.md) (packaging only) |
| [0014](./0014-agent-tab-group.md) | Agent tab group | |
| [0015](./0015-skill-distribution-via-installer.md) | Skill distribution via the installer | refined by [0041](./0041-the-skills-tarball-is-fetched-once.md) |
| [0016](./0016-deferred-security-boundaries.md) | Deferred security boundaries (M1, M2) of the local single-user positioning | |
