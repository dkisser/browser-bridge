# The host can see what is read-only and what is granted

The MCP tools carry no annotations, so a host that decides per tool whether to ask
has nothing to decide with, and the control plane cannot tell an agent whether a
command will be held — it learns by being denied, one wasted round trip at a
time. Tools that only read declare `readOnlyHint`; `tab_close` declares
`destructiveHint`; tools that change a page declare nothing, `navigate` and
`tab_new` included. A read-only query reports an origin's read and write grants and
the current permission mode, so an agent can tell before it acts. A batch member
without `tab_id` is rejected at the tool with a readable error instead of becoming
an unapprovable `origin_blocked` inside the extension. **Decided, not
implemented.**

## Considered Options

- **Marking `navigate` and `tab_new` read-only as well**: rejected. They change
  what a tab holds, and a host that auto-approves on the hint would wave
  navigation through on the strength of a claim that is only true inside our own
  policy.
- **Documented allowlists only**: rejected. Every host would have to be told by
  hand what this server already knows, and the instructions would rot.

## Consequences

- The hints are advisory. Enforcement stays in the extension (ADR-0006); a host
  that ignores them changes nothing, and a host that trusts them cannot grant
  anything the extension will not still gate.
- Reporting grants tells the agent which origins are approved and at which level.
  It confers no capability the agent did not already have — the same facts reach
  it through denial text today, one round trip later.
- The query is read-only. No command may change a grant or the mode: ADR-0038
  keeps the mode human-only, and a grant is a human's answer.
- A batch member without `tab_id` fails at the tool, where the error can say what
  is missing, rather than inside the extension where the same condition becomes a
  hard deny with no approval path.
