# Let agents propose site knowledge from observed operations

Extends ADR-0018 and preserves the ownership boundaries of ADR-0028. A successful scoped snapshot can return far less data than a full page and still miss the user's target. The agent knows the task, while Bridge can verify which operations ran and what they cost.

## Decision

Bridge may flag a learning opportunity in a tool result. An agent may also volunteer feedback without a prompt. In one optional call the agent links its assessment to an observed operation and supplies the purpose, outcome and relevant conditions. Bridge derives operational details from the trace and continues background learning when feedback is absent.

Agents may submit low-trust candidates without per-entry user approval. Bridge owns validation, recommendation and retirement. Candidate submission grants no permission to execute actions or edit a curated guide or routine. Keep page content and private values out of reusable claims.

## Consequences

The feedback channel can carry misleading claims, including claims induced by a page. Retain the evidence link and check applicability on the live page. Promotion and retirement criteria remain open.
