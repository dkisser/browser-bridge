# Expose read learning eligibility and distinguish feedback errors

Extends ADR-0059 and ADR-0060. In the [Gmail trial](../evidence/memory/17-feedback-diagnosis.md), every failed new-strategy submission returned the same message, and a read that qualified for discovery looked identical to one that did not unless a `learningOpportunity` prompt happened to fire.

## Decision

1. **The service computes eligibility on every single `snapshot`, `gettext` and `gethtml` result.** `LearningInfo` carries `learningEligibility` (`candidate`, `recall_only`, `none`) and a safe, page-free `learningReason` (for example `structural_css`, `recall`, `whole_page`, `attribute_value`, `ref_selector`, `read_failed`, `unsupported_scope`, `expected_guard`). `FinishRead` and `MemoryRequest` share one classifier (`classifyRead`), so a read reported as `candidate` is exactly a read that discovery feedback accepts. Eligibility is independent of whether a `learningOpportunity` prompt fired: a first scoped read on a fresh tab has no reduction baseline and is still a `candidate`.
2. **Recall eligibility is distinct from candidate eligibility.** A read executed with a Recall ID reports `recall_only`: its outcome can validate or retire the recalled knowledge version, but it never creates a new candidate.
3. **Feedback failures carry stable codes, a safe reason and a next step.** `MemoryError` maps onto `ResponsePayload` as `error = <code>`, human-readable `message` (including the hint, matching `appendHint`), and structured `memory: {code, reason, hint}`:
   - `unknown_operation` — missing, unknown or expired `operationId`; read again.
   - `read_not_learnable` — the operation cannot create a candidate; `reason` carries the classifier's code.
   - `purpose_required` — discovery `success` without a purpose.
   - `invalid_purpose` — purpose failed validation; `reason` carries `too_long`, `disallowed_characters`, `no_letters` or `identifier_like`.
   - `operation_failed`, `no_recall_evidence`, `unsupported_outcome`, `unknown_recall`, `recall_override`, `recall_document_mismatch`, `knowledge_superseded`, `knowledge_limit`.
4. **Purpose failures do not consume the operation.** `e.result` is only cached after a successful write or validation, so retrying the same `operationId` with a corrected purpose succeeds once and remains idempotent.
5. **Adapters render the same facts.** CLI JSON merges `learningEligibility` / `learningReason` into read results and emits `error`, `reason`, `hint` on failure; CLI human output prints the eligibility line and `Error: <message with hint>`. MCP appends `learning_eligibility` to read text and attaches `{status, error, message, reason, hint}` as `StructuredContent` on tool errors.

## Consequences

- Benchmarks and blind evaluations can record eligibility, prompt presence and safe reason codes instead of raw selectors, operation IDs, page data or purpose text.
- Adding a new admission rule requires updating `classifyRead` and the feedback path together; neither adapter re-implements the policy.
- Existing non-memory error mapping (`command_failed` in the CLI) and the frozen extension envelope are unchanged.
