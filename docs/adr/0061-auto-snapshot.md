# Resolve verified read strategies before building a tree

Extends ADR-0056 and ADR-0060. In the [Gmail trial](../evidence/memory/13-blind-gmail.md), five of six sessions using a recommendation had already requested a full tree.

A single unscoped snapshot defaults to `auto`. The extension observes document identity, view, URL and landmarks under normal page permissions. The service looks up the host and requires matching URL digest and landmarks. Only verified strategies can replace the tree. Return `mode: context`, document ID, title, URL and up to three verified recommendations with fresh Recall IDs under the existing budget. Context preserves the latest tree's refs. Execution rechecks document, view and landmarks.

A miss, including candidate-only knowledge, costs another extension request within the same tool call. Bind it to the observed document and request an interactive tree with applicable suggestions. Propagate denials and stale documents. Explicit interactive, full, selector-scoped reads, replays and batch members retain tree behavior. Callers relying on the legacy tree shape should specify the filter.

The Agent decides whether the purpose fits. An unrelated recommendation can cost another tool call. Request interactive for refs or full for text. No task identifier or intent classifier is required.
