# Roadmap

Browser Bridge helps any agent complete authorized tasks in a user's real,
logged-in browser with fewer repeated model decisions and trustworthy results.

This document records product direction and current priorities. For exact current
behavior, use [CONTEXT.md](CONTEXT.md) and the code. For the reasons behind a
decision, use the linked ADR. Concrete work and its progress live in
[GitHub Issues](https://github.com/dkisser/browser-bridge/issues).

Last reviewed: 2026-12-31. Review this document at each release.

## Direction

The long-term goal is that repeating a task tomorrow should require fewer model
judgements than performing it today, without weakening correctness or user
control.

Four principles guide that work:

- **The user stays in control.** Permissions, approval and takeover apply to
  single actions, batches and reused workflows alike.
- **Observation stays separate from learned knowledge.** Snapshots describe the
  current page; memory is pulled explicitly and checked against the live page.
- **Programs handle settled rules; agents handle ambiguity.** Reuse a verified
  flow where possible, stop on uncertainty, and return control with useful facts.
- **Claims require evidence.** Prefer task correctness first, then measure model
  decision rounds, total time, token cost and human intervention.

The background, logical layers and evaluation approach are in the
[next-generation design](docs/next-generation-design.md).

## Current focus

Every item needs a tracking Issue before implementation starts. Acceptance of a
direction does not commit it to a release; a version Milestone does.

### Validate reusable mail Skills

**Status:** accepted; next validation in ADR-0077.

Build Gmail and QQ Mail Skills for querying unread mail from the last seven
days. Test a first run and a next-day run with fresh agents given only the
natural-language request, with and without the Skill.

**Success means:** result completeness, model decision rounds and human
interventions are recorded for both groups. Site-specific selectors, parsers and
step ordering remain in the Skill. See
[ADR-0077](docs/adr/0077-task-reuse-belongs-in-agent-skills.md).

### Make repeated failed judgements measurable

**Status:** accepted; not implemented.

Derive **failure runs** from the existing trace in the bench harness. A failure
run counts consecutive failed round trips for one command on one tab; it is a
proxy for repeated judgement, not a model-turn or task metric.

**Success means:** the ADR-0068 cases are covered, including batches, soft
failures, intervening commands and stream boundaries, and external comparisons
can use the resulting counts. See
[ADR-0068](docs/adr/0068-a-failure-run-is-the-unit-we-can-measure.md).

### Run the information-rich query experiment

**Status:** partially implemented; the query-specific result and comparison
experiment remain.

The delivered foundations already include post-action facts for `click`, `type`
and `select`, plus bounded table skeletons. The remaining experiment builds on
them to return effective filter values, structured result rows and pagination
state after a query, with a specific reason when conditions do not match, the
page is still loading or pagination is unclear.

**Success means:** a controlled comparison shows whether this small amount of
relevant post-query information avoids a full model reasoning round while
preserving result correctness. The current post-action facts alone do not answer
that question. See the
[query experiment](docs/next-generation-design.md#2-让一次查询返回足够的信息).

## Delivered foundations

These items are part of the current system rather than upcoming work:

- Stable Ref identity and document-bound DOM commands protect actions from stale
  observations ([ADR-0049](docs/adr/0049-snapshot-ref-identity.md),
  [ADR-0050](docs/adr/0050-document-bound-dom-commands.md)).
- The first post-action facts cover `click`, `type` and `select`; default table
  snapshots carry a bounded table skeleton
  ([ADR-0069](docs/adr/0069-the-first-table-skeleton-and-post-action-facts.md)).
- Snapshots contain observation only. View-scoped read strategies are pulled on
  demand and rechecked when recalled
  ([ADR-0064](docs/adr/0064-snapshot-observes-and-memory-is-pulled.md)).
- Repeated task flows can live in user-authored agent Skills without a separate
  Bridge-owned runtime
  ([ADR-0077](docs/adr/0077-task-reuse-belongs-in-agent-skills.md)).
- An initial real-agent Gmail study compared learned read strategies across nine
  independent sessions. All sessions answered correctly; the verified-strategy
  group used 9.7% less uncached input on average, with no stable speedup. This is
  initial evidence from one account and one task, not a cross-site guarantee
  ([Gmail blind study](docs/evidence/memory/13-blind-gmail.md)).

## Next candidates

These are directions to consider after the current focus produces evidence. They
are not release commitments:

- Extend post-action facts beyond `click`, `type` and `select` when a real task
  demonstrates the need and the response shape is designed and tested.
- Add structured reading capabilities when real tasks reveal semantic gaps that
  snapshots, table skeletons and scoped reads cannot cover.
- Evaluate the current pull-only read strategies across more sites, tasks and
  next-day repetitions. The initial Gmail study is complete, but its single-site
  result does not establish broader value; fixture measurements remain mechanism
  checks.
- Turn a repeated obstacle across several tasks into a proposal for a general
  Browser Bridge capability. A site-specific obstacle belongs in that site's
  Skill or guide.

## Explicit non-goals

- A dedicated Bridge-owned Routine discovery, management or execution system is
  not planned. Reconsider only under the conditions in ADR-0077.
- Site-specific selectors, parsers and business-flow ordering do not belong in
  the general browser capability layer.
- Learned knowledge is not injected into observations and does not replace a
  check against the live page.

## Propose or change planned work

Open a [feature request](https://github.com/dkisser/browser-bridge/issues/new?template=feature_request.yml)
that starts with the user problem and how success would be judged. Maintainers
use `needs-triage` while evaluating a proposal and `ready-for-agent` or
`ready-for-human` when the scope is ready for implementation. `help wanted` and
`good first issue` mark opportunities for external contributors.

A proposal may be accepted without being scheduled. Work enters a release only
when its tracking Issue is assigned to that version's Milestone. Unfinished work
is explicitly moved back to the backlog or carried into a later milestone at the
release review.

Cross-cutting changes should link their design discussion and alternatives. Once
an architectural decision is made, record it in a new ADR; do not rewrite the
historical record. See [CONTRIBUTING.md](CONTRIBUTING.md) for the contribution
and verification workflow.
