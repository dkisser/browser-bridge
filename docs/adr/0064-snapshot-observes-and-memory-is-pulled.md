# Snapshot observes; memory is pulled, as view-level read strategies

Supersedes ADR-0019, ADR-0024, ADR-0056, ADR-0057 and ADR-0061; amends ADR-0022, ADR-0025, ADR-0026, ADR-0034 and ADR-0060. Snapshot had grown into a memory query: an unscoped call could return no tree at all and instead hand back verified recommendations, a site map with live refs, failure lessons and working sequences (ADR-0061, ADR-0019, ADR-0024). That mixes what the page says with what the control plane believes about the site, and it lets an agent read a stored claim as if it were an observation. We decided a snapshot returns observation and nothing else, memory is delivered only by pull, and the machine-learned content shrinks to one kind: read strategies scoped to a page view.

## Decision

### A snapshot carries observation, never site knowledge

A `snapshot` returns what the extension observed on the current document: the pseudo-tree or its context fields, refs, document ID, title, URL and truncation stats. No site map, no failure lessons, no working sequences, no recommendations, no guide pointer, no stale notice.

Learning plumbing stays on the result: `operation_id`, `learning_eligibility`, `learning_reason` and the `learningOpportunity` prompt (ADR-0059, ADR-0062). They say "this read can be remembered"; they carry no claim about the site.

`auto` is removed. The default filter returns to `interactive` (ADR-0002): finding what can be acted on is the snapshot's job, reading content is `get_text`'s.

### Entry is no longer snapshot-first

A read whose strategy is already verified may be issued directly, by Recall ID or by its stored structural selector, without observing first. ADR-0055's execution recheck still applies and still refuses on mismatch, never broadening a scoped read to the whole page. Observation stays the fallback whenever a strategy does not apply.

### Memory is delivered by pull, keyed on host and the observed URL

Landing (`navigate`, `tab:new`, `goBack`/`goForward`, `refresh`, `tab:switch`, `wait:navigation`) carries one fixed-shape **memory pointer**: this host has learned knowledge, and how to pull it. It never carries the knowledge. That generalises ADR-0034's guide pointer from guides to all memory.

`memory_show` / `bridge memory show` take the host and the URL the agent observed — the `url` a snapshot reports — and stay a pure store read: no `tab_id`, no browser round trip, no approval surface (ADR-0039 stands). Bridge reduces the URL to host plus path, query and fragment dropped, and returns the strategies whose view matches, each with purpose, status, structural conditions, last-adopted time and command; then the host's site guide (ADR-0033). Structural conditions are labelled unverified: nothing has been checked against a page. `memory_search` takes the same key instead of `tab_id`.

A pull without a URL returns every strategy for the host, labelled as matched to no page — ADR-0026's offline labelling, now applied to strategies rather than refs.

MCP tool descriptions name `memory_show` / `memory_search` and what they answer (ADR-0003). The skill keeps one mandated step: pull before writing a routine.

### One machine-learned kind: read strategies, scoped to a page view

**Page View** is the scope of a read strategy: a host, a path with query and fragment removed, and the structural conditions that must hold. A page belongs to the view when host and path match and every condition holds; otherwise the strategy is not applicable — no recommendation, no advice, no inference.

The structural conditions are the strategy's own selector matching on the page, plus the landmarks ADR-0056 already used, now necessary rather than supporting. The full-URL digest stops being identity: fragments were already redacted out of the trace, so on hash-routed sites it could not tell views apart, and a changed query string only ever cost recall. Path identity is stored as a digest of host plus path, so no path value reaches disk (ADR-0018, ADR-0025, ADR-0030).

ID-shaped path segments are not collapsed: `/orders/12345` and `/orders/12346` are different views and learn separately. The cost is real — the same list under many record IDs is explored once per ID — and it is accepted until real sites justify a rule.

There is no cross-site layer and no site-level machine layer. Generic web knowledge belongs to the skill and to the model; site-wide semantics — why a step exists, which banner to dismiss first — belong to the human-written site guide (ADR-0028). A site-level machine layer would need signals the trace cannot produce, and a wrong cross-site claim would poison every host at once.

### The passive learner stops; map, failures and procedures stop being written

`map`, `failures` and `procedures` (ADR-0024, ADR-0025, ADR-0057) had exactly one consumer: rendering them to the agent. Nothing read them to make a decision. `failures` in particular never participated in invalidating a strategy — that path runs through `invalid` feedback (ADR-0052, ADR-0054) — and it was written without any corroboration, so a single transient error could sit in a card indefinitely.

They stop being learned and written. Existing cards still parse, their entries read as empty, and they disappear when the card is next rewritten. No migration deletes user data. The redacted stream keeps the raw operations (ADR-0018, ADR-0020), so any of it can be re-derived.

Learning is now one path: an operation issues an `operation_id`; explicit `memory_feedback` with a purpose creates a candidate; explicit adoption through a Recall ID plus a semantic `success` verifies it; `invalid` makes it suspect, and two consecutive failures retire it (ADR-0051, ADR-0052, ADR-0054, ADR-0058, ADR-0059). Admission rules for selectors and purposes are unchanged (ADR-0063).

### Strategies age, minimally

Each strategy records when it was last recalled and adopted, and a pull shows it. When a host reaches its strategy cap, the least recently adopted entry is evicted instead of refusing a new candidate. Silence never demotes a verified strategy: not being used is not evidence of being wrong.

## Considered Options

- **Keep injection, but only on landing.** Rejected: the landing announcement is where the agent is least able to judge applicability, and it left the CLI — which never received a card — permanently blind to memory.
- **Pull with `tab_id` so Bridge can verify conditions live.** Rejected: `tab_id` is a transient handle, while a strategy's identity is host plus path plus conditions. It would have made the only delivery path depend on a live tab and turned a store read into a browser call. The execution recheck already gates correctness.
- **Collapse ID-shaped path segments so views become reusable.** Deferred, not rejected: any rule is a guess before real sites are measured, and under-folding would write a record ID into persistent memory. Separate learning is the safe default.
- **Keep `map` as view-level "where the content is".** Rejected: its only useful form was live refs, which required injection at snapshot time, and its learning signal overlaps a strategy's while carrying no purpose, no command and no lifecycle.
- **Keep `failures` as internal evidence.** Rejected once the code showed there was no internal reader; keeping the write path for a consumer that does not exist is dead weight.
- **Auto-demote a strategy that has not been adopted for a while.** Rejected: silence usually means nobody ran that task, and demotion would force a confirmation round on knowledge that was never shown to be wrong.

## Consequences

- The only machine content an agent can receive is a read strategy, and only by pulling it. A wrong strategy costs a call; it can no longer arrive inside an observation the agent was going to trust.
- The fixture baseline (6.75 to 4.75 calls per task) measured the map and failure tiers and is void with them; `internal/memory/bench`'s `Rejects`, `CardOffered` and `CardUsed` need redefining. The strategy path has its own evidence (the Gmail blind runs under `docs/evidence/memory/`), which does not cover the removed tiers.
- ADR-0022's compressor has no object left — it compressed a card's stored call sequence — and is retired with it, along with `BRIDGE_MEMORY_API_KEY`, `BRIDGE_MEMORY_MODEL` and `BRIDGE_MEMORY_BASE_URL`.
- The stream keeps being written (ADR-0020). Its readers are now `bridge memory history`, `bench record` and the planned Audit trail; `learner.cursor` and `learn_run` records have no writer once the passive learner stops.
- ADR-0055's Resolvable and Advisory kinds have no field in the code today and are recorded as unimplemented, like Routine (ADR-0028, ADR-0029): the vocabulary stays, the present tense does not.
- A redesign that breaks a view's conditions leaves its strategies silently unrecallable until eviction. "Not applicable" produces no signal by design, and minimal aging is what keeps the cap from filling with dead entries.
- The three-tip and 1200-character budgets were injection budgets. A pull returns whatever matches and needs its own bound.
- Surfaces the implementation round must change: `skills/browser-bridge` (snapshot-first flow, card injection), `skills/browser-bridge-memory` (layering rule, card sections), MCP tool descriptions and renderers, CLI output, `bridge memory learn`, `internal/memory/{learn,recall,manager,knowledge,types,bench}`, `internal/core/{knowledge,router,wire}.go`, `internal/http/{tools,tools_data,feedback,tools_memory}.go`, `internal/cli/{send,feedback,memorycmd}.go`, and `docs/memory-implementation-plan.md`, which is void.
- The evidence for this round is in `docs/evidence/adr-0064/`: the gate before and after the change, the Go and Bun test output, the golden tools/list check, and the end-to-end walk of the pull chain.
