# Snapshot refs follow element identity within a document

Amends ADR-0001 and clarifies the DOM-order description in ADR-0025.

A full Snapshot of buttons A and B used to stamp them with `e1` and `e2`.
A subsequent Snapshot scoped to B restarted numbering at `e1`. Both buttons
then had the same attribute, so clicking B's new Ref clicked A. Clearing old
attributes would remove duplicates but still let a stale Ref address a new target.

The content script now assigns monotonically increasing IDs to elements on
first encounter using a WeakMap. It resolves a scoped root against the previous
index and publishes a new index only after rendering succeeds. The index holds
weak references to the latest walk's targets. A command rejects a missing target
or one whose root is no longer the current document. Page attributes no longer
participate in Ref resolution.

The wire shape stays `@eN`. A scoped walk excludes targets outside its scope.
After navigation, callers must take a fresh Snapshot because numbering is local
to each document. A site can also reuse a DOM node for different business data,
so element identity alone cannot verify an order or other business record.
