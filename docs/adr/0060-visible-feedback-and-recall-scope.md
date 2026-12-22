# Show learning metadata by default and scope repeat validation

Extends ADR-0059 and ADR-0054. Agents need to discover feedback opportunities from ordinary CLI output. Include available operation IDs, recommendations and feedback prompts by default in human and JSON output. Preserve existing result fields and expose metadata on eligible failures too. No opt-in flag is required.

Coalesce validation for the same browser, tab, document and knowledge version even when a Recall ID is reissued. A document can change views without navigation. When the current view cannot be verified, offer advice only. If document identity is missing, withhold promotion.
