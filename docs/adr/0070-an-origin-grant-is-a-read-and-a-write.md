# An origin grant is a read and a write

An origin's approval is a single slot today, so "Always" on an origin waves reads
and writes through together. A human who wants an agent to keep *reading* a site
they own — verifying a checkout page they just changed, run after run — without
letting it act there has no answer that says so, and the only safe answer left is
a one-time grant, which is why a read-heavy task asks on every call. An origin's
grant becomes two levels, **read** and **write**, each scoped to the browser
session or to always. The card offers five answers — read·session, read·always,
read+write·session, read+write·always, deny — and the Origins panel shows both
levels per origin and can revoke each. A granted level runs silent in every
Permission mode; the mode still decides only whether an *unanswered* level asks.
A read grant covers the manifest's whole *read* level (`navigate`, `tab:new`
carrying a URL, `snapshot`, `gettext`, `gethtml`) plus `screenshot` under
ADR-0071; a write grant covers `click`, `type`, `select`, `scroll`, `hover`. Form
submission, password and credit-card fields and closing a human's tab stay
outside both and ask every time. **Decided, not implemented.** This amends
ADR-0007 and ADR-0038.

## Considered Options

- **A second table of read-only standing grants beside `origins`**: rejected. Two
  approval concepts for one origin, and every card would have to explain which
  one it is asking about — the drift this round is trying to remove, reintroduced
  as a data structure.
- **A per-command "always allow this command" button**: rejected. It cannot
  express "read forever, write never" as one answer, and it asks the human to
  grant per command what the manifest already groups into levels.

## Consequences

- Existing `origins` entries migrate to read+write at the same scope.
  `deniedOrigins` keeps one slot: a denial is not level-scoped.
- The Origins panel can add a grant by hand. Without it an origin can never be
  granted in `standard` or `relaxed`, because no command raises an origin card at
  those thresholds — and `screenshot`, which needed an approved origin to run
  silent, could never be satisfied at all.
- ADR-0007's "(this action / this session / always / deny)" becomes five answers
  over two levels; the one-time *origin* answer is gone (ADR-0073).
- `strict` keeps its meaning: it asks about every level the human has not
  answered, and stops at the ones they have.
