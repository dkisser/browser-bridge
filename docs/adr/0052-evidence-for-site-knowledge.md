# Validate site knowledge during ordinary use

Extends ADR-0051. Repeated calls can all succeed on one page while the agent is still exploring. A failed call can also reflect a missing prerequisite. Recommendations need evidence from later tasks and a way to express uncertainty.

## Decision

Bridge uses deterministic signals to flag recovery after failure, a substantial reduction in observation cost, or a replacement for a failed recommendation. The agent can decline the prompt. These signals alone cannot validate a claim.

| State | Recommendation policy |
| --- | --- |
| Candidate | Offer as an explicitly unverified suggestion during relevant work. |
| Verified | Prefer after successful reuse confirmed by the agent in a separate task under applicable conditions. |
| Suspect | Suspend normal recommendations on credible contradictory evidence. A confirmed wrong target warrants immediate suspension. |
| Retired | Exclude from recall after confirmed obsolescence or replacement. |

Count at most one success per task for a claim. Missing prerequisites or unexplained errors do not count against it. Validate during ordinary use without background browsing or extra actions solely for learning. A fresh confirmation can restore a suspect claim.

How callers identify separate tasks and what evidence confirms obsolescence remain open. No state authorizes a browser action or waives a live target check.
