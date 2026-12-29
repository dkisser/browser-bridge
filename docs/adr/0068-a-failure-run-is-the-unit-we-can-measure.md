# A failure run is the unit we can measure

The acceptance question in `docs/next-generation-design.md` asks whether the
agent makes fewer repeated judgements tomorrow. Two things make that
unmeasurable as written: Bridge never sees a model turn, and task identity —
the obvious key for "how many calls did this task cost" — was tried and dropped
(ADR-0053, superseded by ADR-0054, because no agent runtime identifies user
tasks consistently). What the trace can see is a command failing and being
issued again. The measured unit is therefore a **failure run**: consecutive
failures of one command on one tab. **Decided, not implemented.**

## Decision

A failure run is a maximal sequence of failed round trips sharing a tab and a
command.

- **Failures are `error` and `soft`.** `soft` is a read that returned a page
  instead of an answer; it is the most expensive kind of waste and counting it
  as success would erase it. `timeout`, `skipped` and `router_error` are recorded
  in the trace but do not extend a run: a batch that ran out of budget is the
  bridge's problem, not a repeated judgement, and a synthesized connection error
  is not a fact about the site.
- **A success ends a run.** Other commands in between do not — an agent that
  dismisses a banner between two failed reads is still pursuing the same read.
- **Length counts round trips, not trace records.** A batch is one round trip;
  its member failures are counted separately and never added to the length.
  A batch with at least one usable member is a success and ends the run.
- **No time window.** A run is relative to the stream segment that is read:
  rotation at 16 MiB and a process restart cut it, and that is the honest
  boundary. A timeout constant would be a guess with no data behind it, which is
  the reason ADR-0064 deferred its own rules.
- **Nothing is written.** The trace stays raw material (ADR-0020); a run is
  derived at read time by joining command and response records on their envelope
  id, which is also where per-round-trip duration comes from.
- **It lives in the bench harness**, behind the `bench` build tag (ADR-0048), not
  in the shipped binary. Its consumer today is the question "is this worth
  continuing to build".

## What was rejected

| Rejected | Why |
| --- | --- |
| Keying a run on the target (selector shape or Ref) | An agent that changes its selector after each failure is the exact pattern worth seeing; keying on the target splits one pursuit into unrelated short runs. It also requires answering "are these two commands aimed at the same thing", which is the question task identity already failed to answer. |
| Counting trace records | A batch's members are separate records, so an agent that batches ten reads would look worse than one that sends them one at a time — the metric would punish the direction the product is moving in. |
| A time window | A magic number, and no real-site data to choose it with. |
| Writing runs or attempt counters into the stream | A derived quantity in an append-only raw stream, and a chain id computed at write time is wrong after rotation or restart. |
| A user-facing command | The audit trail's shape is still undecided (`CONTEXT.md`); a read surface built now would likely be rebuilt. |

## Consequences

- The number under-counts. The trace queue drops records when it is full, so a
  run can be cut in two or lose a failure. That is the conservative direction:
  it understates waste rather than inventing it.
- A run is not a task. It answers "how many round trips were burned before this
  command produced an answer on this tab", and nothing about the agent's intent.
- It is a proxy. Whether the agent actually made fewer repeated judgements is
  decided by an external comparison — same model, same starting state, two
  groups that do not know which they are in — with the trace supplying the
  counts. A fixture baseline stays a mechanism check, never the conclusion.
- `bridge memory history` keeps its meaning: it is the store's own audit, not a
  behaviour metric.
