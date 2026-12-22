# Recall reusable observation strategies through existing commands

Extends ADR-0054 and preserves ADR-0050. A Gmail conversation row can keep the same structure as messages change. The selector `tr:has([data-thread-id])` located the first conversation in our sample. Its result still needs checking on each visit.

## Decision

Every executable recommendation includes its purpose, target scope, tool name and invocation. The CLI shows the command with `--recall-id` and MCP supplies the tool name and `recall_id` argument. Bridge resolves the strategy behind the ID. A matching call without the ID cannot establish explicit adoption. Successful execution still requires separate semantic confirmation to validate the knowledge.

| Kind | Example | First release |
| --- | --- | --- |
| Executable | Read a scoped snapshot using a stable structural selector | Direct reuse through `snapshot`, `gettext` or `gethtml` |
| Resolvable | Find a unique control by role and name on the live page | Advice only |
| Advisory | Distinguish orders by their order number | Advice only |

Long-lived strategies exclude document IDs, Refs, complete element signatures and private values. A page pattern can narrow the recommendations. Before execution, check current applicability and permissions. If resolution fails, report it and leave exploration to the agent. Never silently broaden a scoped read to the entire page.

## Consequences

Validation status and executability are independent. A verified tip may still need human or agent judgment. Advice has no directly observable adoption event. This decision grants no authority to replay a routine or perform a write.
