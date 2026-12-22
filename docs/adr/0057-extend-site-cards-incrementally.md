# Add read-only strategies to existing site cards

Extends ADR-0024 and implements the storage direction for ADR-0055. Existing maps, failures and procedures help the simulated agent, but their evidence cannot establish that a particular parameterized read met the user's goal.

## Decision

Add an optional collection of independently versioned knowledge entries to each Site Card. Read older cards as having an empty collection. Preserve Map, Failures and Procedures and continue using the existing store and single writer. Keep Recall IDs transient.

## Consequences

An old sequence never becomes an executable strategy through migration. Both learning paths must preserve each other's updates. Test the full loop first with a scoped inbox snapshot, including explicit adoption and semantic feedback. Reconsider a unified model only after measuring overlap and reuse in practice.
