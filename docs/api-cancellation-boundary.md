# API and cancellation safety boundary

- `TOOLBOX_API_TOKEN` grants read/preflight access.
- `TOOLBOX_API_MUTATION_TOKEN` is required for staging mutation, must differ
  from the read token, and must be at least 24 characters.
- POST /v1/operations/stop requests cancellation of the active API update.
  HTTP 202 is not confirmation that any external Docker/SQL process stopped.
- Only one expensive artifact request is admitted per API process; health and
  status remain available. This is not a filesystem-wide disk quota.
- A canceled or timed-out command with uncertain external termination blocks
  automatic compensation. Offline operator recovery requires independent
  verification that all writers have stopped. The operation remains unresolved.
- The standalone bundle-signature-verify command authenticates compressed bytes
  before archive parsing.
- Docker MariaDB dumps explicitly request routines, events, triggers and
  drop-table statements. Required database privileges must be validated;
  an import alone still does not remove objects newly created by a failed
  migration. Do not treat it as full schema reconciliation.
