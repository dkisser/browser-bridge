# Narrow site knowledge at landing and refine it on observation

Extends ADR-0019 and ADR-0055. A host can serve an inbox, search results and individual conversations. Sending every tip consumes context, while matching exact URLs or entire page signatures misses reusable strategies.

## Decision

1. On landing, narrow candidates by host and available safe URL patterns. Recommend a strategy immediately when the evidence suffices.
2. When a current snapshot becomes available, refine the selection using structural evidence. Do not request an extra snapshot solely for recall.

The agent supplies the purpose and conditions in which a strategy applies. Bridge matches observable evidence with deterministic rules. The core requires no additional model for learning, matching, ranking or retirement.

Offer at most three relevant items per automatic response within a character budget. Offer fewer when evidence or space is insufficient. Support explicit search for additional knowledge. Search preserves the same applicability and execution checks.

## Consequences

Gmail routes such as `#inbox` and `#sent` share the same persisted URL because trace redaction removes fragments. That URL alone cannot establish the view. Missing evidence leaves the view unresolved. Raw search terms and conversation identifiers must stay out of reusable knowledge.
