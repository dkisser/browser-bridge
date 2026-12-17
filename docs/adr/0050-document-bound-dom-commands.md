# Bind DOM commands to the observed document and validate Ref semantics

Amends ADR-0049. A tab survives navigation and a DOM node can change from View to Delete. The caller carries the Snapshot's documentId once per command, and the content script checks the document and the target's observed semantics at use time.

## Contract

A Snapshot returns a fresh document's opaque ID alongside its tree. The ID stays stable across snapshots of that document. Send it back in params.documentId (MCP document_id, CLI --document-id), including inside each batch member. Never fill it from the latest state of a tab. Repeating it on every Ref would spend the snapshot budget without protecting CSS or text selectors.

Click, type, select, scroll, hover and every Ref access require the original ID. Snapshot, gettext, gethtml and wait:element without Refs can omit it or pass null to observe the current document. The string "current" has no special meaning and fails. After navigation observe the destination first, then issue bound actions in a subsequent request. This breaks scripts that acted without observing. Upgrade the extension and clients together.

## Consequences

A Ref binds a DOM element and its observed role, name, destination and control semantics. A changed target gets a new Ref even if another caller snapshots it first. Unrelated mutations do not invalidate the whole document. CSS and text address the live DOM and may add expected role, name, href or type. Reject failed checks without reissuing the action. Obtain a new Snapshot and reconsider the intent.

Same-document navigation and indistinguishable controls on recycled rows still require application-specific checks. A matching Ref cannot attest to an order number absent from the target. This decision covers DOM commands, not tab management or navigation.
