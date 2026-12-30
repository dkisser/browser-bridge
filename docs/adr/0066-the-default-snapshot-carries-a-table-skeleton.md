# The default snapshot carries a table skeleton

The reading flow the skill teaches is: take a `snapshot`, find the content
container in it, then `get_text` that container. The default filter is
`interactive`, and that filter drops bare structural containers as lines —
`table`, `row` and `cell` are not interactive roles, so a table is invisible in
the default tree: the agent sees the links and buttons inside it and cannot see
the table that holds them. The step the flow depends on ("locate the container
in the snapshot") has nothing to locate, and the agent either guesses a selector
or spends a second `full` snapshot to see the shape. The default tree carries a
table skeleton instead. **Decided, not implemented.**

## Decision

A table renders in the `interactive` tree as:

- one line for the table itself, carrying a Ref;
- the header row's column names;
- one or two sample rows carrying real cell text;
- one note line under the table, saying how many sample rows of how many
  rendered rows were shown.

**`table` joins `REF_ROLES`; `row` and `cell` do not.** The Ref is what lets
the agent read the container with `get_text` and lets the extension recheck the
target's meaning at execution time (ADR-0049, ADR-0050). A structural selector
printed next to the skeleton would not be rechecked, and ADR-0063/0065 have just
narrowed which selector shapes are admissible at all.

**The note lives in the tree, not in the stats line.** The stats line is one
line for the whole snapshot and cannot say which table it is about; a page with
three tables would need three facts in one place that has no room for them. The
note is written so that the memory digest cannot parse it — it starts with a
capital letter, so `parseSnapshotLine` reads an empty role token and rejects the
line (`internal/memory/snapshot.go`). A parseable note would enter the shape
hash, which is a fingerprint of the page's structure and is asserted by tests to
change with structure and not with wording; our own output note is not page
structure.

**The note carries rendered rows, never a total.** A virtualized list mounts
only what is on screen, so the DOM's row count is not the table's row count, and
the total usually exists only as page copy ("1–50 of 1,234") that we do not
parse. When the walk truncated at `MAX_VISITED_NODES`, the note carries no count
at all: at that point we have not seen the whole table.

**Sample cell text does not reach disk.** Only nodes carrying a Ref enter
`PageDigest.Nodes`, and `row`/`cell` carry none; the shape hash is computed over
depth, role, level and attribute keys, never over names. So the sample text
reaches the agent's context and nothing else.

## What was rejected

| Rejected | Why |
| --- | --- |
| A new structured-read command | The agent would have to learn the table's shape from a snapshot and then spend a second call to read it — the shape is what the pseudo-tree is for. |
| A third `filter` value | ADR-0064 fixed the filter vocabulary four days before this decision; a third value amends it for a case the existing two can express. |
| The skeleton only under `full` | The gap is in the default path. `full` already shows table, row and cell lines, and its default budget is small enough that a real table reaches the text-suppression tier anyway. |
| One line per row | `row` carries no name and no Ref, so a run of `row` lines says nothing the table line does not. |
| Rewriting the stats line | It cannot express per-table facts, and it is rendered independently by the CLI and the MCP adapter. |

## Consequences

- The default snapshot grows by a few lines per table. It is bounded by the
  existing 8000-character interactive budget.
- The Ref surface grows by one role. A page with several tables now numbers
  each of them.
- The skill needs one sentence saying that a `Note:` line is our output, not
  page structure — otherwise a reader may treat it as an element.
- Data is still read with `get_text`. This decision makes the container
  findable; it does not replace the read.
