# Customer bootstrap (R4 foundation)

`update-toolbox init` is read-only discovery. It reports OS, CPU architecture,
V1-layout component candidates, possible version filenames, Compose files and
available executable paths. Use `--root` for a non-default installation path.
It never executes Docker or Supervisor, reads credentials or treats a candidate
as an approved source release. It never follows symlink candidates.

`update-toolbox init --output /existing/private/config/runtime.json` publishes
a new private runtime JSON without overwriting existing files. The parent must
exist. The generated target is Linux plus detected architecture, not a distro
pin. State, bundles and durable backups use /var/lib/update-toolbox; directories
are not created automatically. The configuration is intentionally non-executing:
no approved versions, root bindings, signing keys or commands are invented.
A discovery report always has ready_for_update=false.

## Remaining release gates

- Actual installed version contract and Compose project/service inventory.
- Trusted product adapters, writer fences, health checks and database
  credentials, verified against approved product sources.
- Authenticated API client integration (legacy unauthenticated GET mutations
  and Docker bridge binding cannot simply be re-enabled).
- Product-specific Composer build, complete organization restore scope and
  supervised self-update acceptance.
- Cross-family VM fault/reboot, recovery and customer acceptance tests.

Do not deploy to customers or enable staging_execution from this bootstrap
alone. A green build does not certify real product acceptance.

## Tenant lock identity

New organization operations (including reconciliation) bind their exact ID
to the existing durable Linux lock. Offline `operation clear-stale-lock ID
--ack-offline` checks that binding and a dead owner, even if a successful
full-update journal is still present. An unresolved or corrupt full-update
journal still blocks clearance. Legacy unbound locks are not retroactively
guessed. Clearing a lock never reconciles tenant data; unresolved progress
continues to block mutations until verified separately.

## Build security gate

The first R4 scan (run 49542308533) reported GO-2026-7052 in the
Go 1.26.11 standard library, fixed in 1.26.12 according to the scanner.
The module now requires 1.26.12. The scanner remains mandatory;
a successful audit of the rebuilt revision is required before publication.
The distro matrix also executes the new init command in isolated containers.
