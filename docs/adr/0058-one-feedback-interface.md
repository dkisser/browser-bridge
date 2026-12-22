# Use one feedback interface for discovery and validation

Extends ADR-0057. Both discovery and validation require a semantic judgment about a particular operation. Use `memory_feedback` for both. A successful discovery can propose a candidate. Validation requires that the observed operation actually used the referenced recall.

Bridge derives reusable parameters from the operation and permits only approved structural values. Exclude document identities, Refs and private data. Keep evidence summaries and necessary deduplication records with the knowledge entry, and use the existing trace for detail subject to retention. No separate evidence store is required.
