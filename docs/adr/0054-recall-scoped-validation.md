# Attribute validation to a recall without requiring task IDs

Supersedes the task identity and independent-task requirements in ADR-0052 and ADR-0053. Browser Bridge cannot rely on every agent runtime to identify user tasks consistently. Bridge issues a Recall ID for a recommendation and counts at most one validation for that recall. The feedback outcomes and Bridge ownership of knowledge state in ADR-0053 still apply.

A candidate needs evidence of later reuse and semantic confirmation to be promoted. Its original discovery and the act of recommending it provide neither. Two recalls may occur during the same user task, so recall counts cannot measure independent tasks. How to verify adoption and deduplicate repeated recommendations remains open.
