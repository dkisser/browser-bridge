# The first version of the table skeleton and post-action facts

ADR-0066 and ADR-0067 were decided as directions and have now shipped as a
first version. Where that version is narrower than the decision — or where
implementing it showed something the decision had not required — this record
amends them. It does not reopen the two binding choices taken while building:
a table's own line is the parent of its subtree, and Refs are assigned by
role (`table` gets one; `row`, `cell` and `columnheader` never do).

## Decision

**Every table-skeleton line Bridge emits is unparseable to the memory-side
parser.** ADR-0066 asked this only of the note line. The header line and the
sample row lines are our output too, and once they started with lowercase
tokens the memory-side parser read them as page structure: `header:` and
`row:` entered the shape fingerprint, and because `parseSnapshotLine` strips
a trailing ` @…` as a Ref, a sample cell ending in ` @e12` became a Ref-carrying
`row` node in `PageDigest.Nodes` — exactly what the `row`/`cell` exclusion
was meant to prevent. The mechanism is the one ADR-0066 chose for the note:
all three labels start with a capital, so the parser reads an empty role
token and drops the line. None of the lines carries a Ref.

**A table with no data rows renders no sample rows.** This narrows ADR-0066's
"one or two sample rows". Sample rows are real rendered rows; a table that
has only a header — or no rows at all — has nothing to sample, so it renders
none. The header line, when the table has a header, and the note line are
still rendered, and the note reports `0 of 0` rendered rows.

**A row counts as the header only when it contains a `th` cell.** The
extension maps `th` to its ARIA role `columnheader` (and `td` to `cell`), and
the renderer treats the first walked row as the header only when it contains a
`columnheader`. A table with no `th` renders no header line and every walked
row is a data row. Before this, `td` and `th` both mapped to `cell` and the
renderer assumed `rows[0]` was the header, so a headerless table had its first
data row printed as column names and its rendered row count came out one
short. `full` gains no lines from this: a `th` line is still one line, now
labelled `columnheader` instead of `cell`, and it carries no Ref.

**Post-action facts cover `click`, `type` and `select` only.** This narrows
ADR-0067's "`click`, `type`, `select` (and the other element-addressing
commands)". `hover` and the rest do not carry post-action facts in this first
version. Those three are the commands that write a value or trigger a URL
change and contribute a read-back; extending the response shape to the others
was considered and deliberately left out of this version.

## What was rejected

| Rejected | Why |
| --- | --- |
| Making the parser skip skeleton lines by prefix instead of changing the renderer | The memory-side parser is not the only reader; a line that looks like a role is a trap for every later consumer. The renderer owns its format, and the existing "capital letter means our output" rule already existed for the note. |
| Keeping `th` as `cell` and carrying a separate header flag on the node | `th` already has an ARIA role; mapping it there keeps the role vocabulary honest and lets both the renderer and `full` filtering reason about it without a parallel boolean. |
| Treating every row containing a `th` as a header row | Tables can have row headers (`th scope="row"`); the header line is a single column-name line for the table's top row. The first row is a candidate header only when it holds a `th`. |
| Adding post-action facts to every element-addressing command now | The commands that need the facts most already have them; widening the response shape for `hover` is a separate change with its own shape and tests. |

## Consequences

- The table skeleton's labels are `Header:`, `Row:` and `Note:`; the skill's
  sentence about them now names all three as Bridge's output.
- A headerless table's note counts every row, and its first row is shown as a
  sample row rather than mistaken for column names.
- Full-filter snapshots label `th` cells `columnheader`; the line count does
  not change.
- `hover` responses still carry only their acknowledgement. Anyone reading
  ADR-0067's parenthetical should read it as narrowed to the three commands
  implemented here.
