# The batch table is pinned to the manifest

`apps/bridge-core/internal/http/tools_batch.go` hand-maintains
`batchTabCommands`, the set of batchable wire commands that act on a tab and
therefore require a batch member's `tab_id`. The command manifest (ADR-0048)
classified commands by safety, executor and batch rules, but had no field
saying "this command acts on a tab", so a newly added tab-scoped command could
drift silently: the Go tool would accept a member without `tab_id` and the
extension would see it as an unapprovable `origin_blocked`.

The manifest gains a `tabScoped` boolean on every entry — true for the
seventeen commands `batchTabCommands` already lists, false for `tab:list`,
`tab:new`, `tab:close`, `policy:status` and `batch`. A Go test in
`internal/http` reads `packages/shared/src/commands.json` the way
`internal/core/manifest_test.go` does and asserts that `batchTabCommands` and
the manifest's `tabScoped` set agree in both directions. TypeScript's
`CommandMeta` carries the field so the manifest shape stays typed. This extends
ADR-0048.

## Considered Options

- **Generate the Go batch table from the manifest**: rejected. ADR-0048 kept
  the manifest a checked-in JSON with tests rather than a code generator, and
  ADR-0012 rejected an IDL/codegen dependency.
- **Infer "acts on a tab" from an existing field**: rejected. `targetInParams`
  says where a selector lives, not whether a tab id is required — `pageinfo`
  and `wait:navigation` act on a tab without it. `pageContext` is about page
  content, and `tab:new`, `tab:close` are tab commands that a batch forbids.
  The property is its own fact and gets its own field.

## Consequences

- Adding a tab-scoped command means setting `tabScoped: true` in the manifest
  and adding it to `batchTabCommands`; the Go test fails until both agree.
- The `tabScoped` set is exactly the batch commands that need a member
  `tab_id`; a command outside it is accepted without one, as `tab:list` is.
