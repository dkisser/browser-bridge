# Verify after acting, in the same round trip

Every check Browser Bridge runs today happens *before* an action: the document
ID must match the one the snapshot observed, a Ref must still carry the
semantics it was indexed with, and `expected` must match the target's role,
name, href or type. None of them says anything about what the action did. A
`click` answers `{clicked}` and a `type` answers `{typed}`, and whether the page
changed is left to the agent's next observation. The extension therefore returns
what it can see after acting, in the response it was already sending.
**Decided, not implemented.**

## Decision

`click`, `type`, `select` (and the other element-addressing commands) return
post-action facts alongside the existing acknowledgement:

- whether the URL changed;
- whether the target is still in the document with unchanged semantics;
- for `type` and `select`, whether the value read back.

**No new command.** There is no `verify` or `assert` command, and the control
plane does not issue a second observation of its own. The extension is already
standing in the page it just acted on: the facts cost a few reads in the same
round trip, and the target semantics it would need to recheck live there, not in
Go.

The verification is an observation of the page. It carries no site knowledge and
no recommendation, so ADR-0064's rule — a stored claim never arrives inside an
observation — is unchanged.

## What was rejected

| Rejected | Why |
| --- | --- |
| A `verify` command the agent calls after acting | An agent that does not call it leaves no trace of having skipped it, and ADR-0054 already dropped task identity for that reason: the design cannot rely on every agent runtime doing the same thing consistently. It would also widen the command surface — manifest entry, safety class, batch rules, MCP tool — for a fact the acting command already has. |
| The control plane re-observing after every action | It doubles the round trips, and the control plane does not know what to observe: which element, and what "took effect" means for it. |
| DOM mutation counts or network activity as the signal | That is a claim about a result, not about an action, and a number like "37 nodes changed" reads as success whether or not it is. |

## Consequences

- Command responses grow. The added facts are small and structural, but they
  land in the agent's context on every action.
- "The action took effect" is still not "the result is correct". A filter can
  apply and return the wrong rows, and business object identity — whether the
  `Delete` button the agent clicked still belongs to order 001 — is out of reach
  of document, element and semantics checks, as the design doc already says.
- `type` reads its value back for the first time; today it re-checks the target
  before submitting and never reads what landed.
