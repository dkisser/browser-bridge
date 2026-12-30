# A one-shot grant is consumed on success

A one-shot grant is consumed at the policy gate today, before the command runs: a
refusal at the execution-point Takeover re-check
(`apps/extension/src/command-executor.ts:471-479`), or a failure inside the
command itself, burns the approval the human just gave. Consumption moves to the
command's success path; the grant stays single-use with a 5-minute TTL. The
one-time *origin* grant — supported by the policy core, advertised by the skill,
and reachable from no button — is removed, and `Grant.singleUse`, which nothing
reads, goes with it: every grant is single-use. **Decided, not implemented.** This
amends ADR-0007.

## Considered Options

- **Consuming at the gate, as today**: rejected. It charges the human for the
  agent's own failure, and the only thing they can do about it is click again.
- **A longer TTL instead of moving consumption**: rejected. The TTL only matters
  when the agent does not retry; the burn happens on the retry the agent does
  make, seconds later.

## Consequences

- One approval now means one *successful* execution. A command that fails can be
  retried under the same grant until it succeeds or the TTL expires. That is the
  trade: the human's click is not spent on the agent's failure, and in exchange a
  single approval can drive repeated attempts at the same action on the same
  origin.
- ADR-0007's "this action" answer no longer exists for origins; the smallest
  answer on an origin card is read·session (ADR-0070).
- `skills/browser-bridge/SKILL.md` must stop describing a one-shot origin grant,
  and the policy core's origin-grant lookup goes with it.
- Consumption moves out of `decideWithState`, which exists to make the decision
  and the consumption atomic; the executor now owns it, so a grant can be matched
  by two commands in flight at once. The command that runs is the one that
  consumes.
