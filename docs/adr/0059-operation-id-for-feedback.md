# Link feedback to a single operation

Extends ADR-0058. Bridge issues a short-lived Operation ID with the result of each eligible `snapshot`, `gettext` or `gethtml` call, including execution failures that may help assess a recommendation. Agents can volunteer feedback even when Bridge offered no learning prompt.

The interface is `memory_feedback(operationId, outcome, purpose?)`. Bridge looks up the recorded operation and any Recall ID used to execute it. This keeps the association unambiguous and avoids asking an agent to repeat the Recall ID.

A successful observation without a recall can support discovery. An observation that used a recall can provide evidence about the corresponding knowledge version. An execution failure alone cannot establish semantic invalidity.
