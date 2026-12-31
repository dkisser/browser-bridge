# Task reuse belongs in agent skills

ADR-0028 and ADR-0029 made a Routine a human-written, replayable shell script and named an embedded runtime as its designated successor. That successor assumed Browser Bridge should own the reuse of repeated tasks. A user-authored agent Skill can already carry the same script together with its natural-language trigger, arguments, result presentation and distribution. Building a second discovery, management and execution system would duplicate that capability without evidence from callers that cannot use Skills.

**Decision:** repeated task flows belong in user-authored agent Skills. Browser Bridge supplies general browser capabilities; site-specific selectors, parsers and step ordering stay in the Skill. A Routine remains a useful name for the replayable shell script a Skill can carry, but there is no dedicated Routine discovery, management or execution system planned. This narrows ADR-0028 and supersedes ADR-0029's embedded-runtime succession plan.

## Consequences

- The next validation is a Gmail and QQ Mail Skill that queries unread mail from the last seven days. Test a first run and a next-day run with a fresh agent given only the natural-language request; compare result completeness, model decision rounds and human interventions with and without the Skill.
- A repeated obstacle across several tasks is evidence for a general Browser Bridge capability. A need specific to one site is not.
- Existing human-written scripts keep their early-landmark check and thaw-on-mismatch behavior. The human-requested write gate from ADR-0028 still applies.
- Reconsider a Bridge-owned Routine system only when real callers without Skills need it, or when many Skills duplicate the same flow-management machinery.
