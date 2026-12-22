# Count independent tasks when evaluating site knowledge

Extends ADR-0052. Retries and repeated measurements can inflate evidence for a claim. The caller supplies task identity when available, without mandatory task start or end calls. Bridge checks feedback against observed operations and counts at most one success per claim per task.

The agent reports one of four outcomes. Bridge owns the resulting knowledge state.

| Outcome | Meaning |
| --- | --- |
| `success` | The operation met the task's need under applicable conditions. |
| `invalid` | The claim failed despite applicable conditions. |
| `not_applicable` | The required conditions were absent. |
| `unknown` | The agent could not judge the claim. |

Only the first two outcomes provide directional evidence. Without reliable task identity, retain experience without crediting independent reuse. Without semantic confirmation, a candidate may remain unverified indefinitely. A successful tool call alone cannot promote it.

How a caller establishes stable task identity remains open.
