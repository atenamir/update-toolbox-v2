# Native staging update integration and release boundary

This revision keeps the V1 operational component sequence but extends the
configured impact graph to affected unchanged services. They receive
maintenance, backup, internal-start, health and release stages, not patches.
Set affected_components from the actual deployment inventory.

For staging_native_service_backup, set staging_execution, a durable_backup_dir,
and trusted service inventory for every affected Baadbaan/Technical service.
Snapshot and database verification use the Go servicebackup implementation.
Configure an independent `<component>.writer-fence-check` command for every
native database service. It must prove all writers are stopped; a successful
maintenance command alone is insufficient. Verify all affected native snapshots
before mutation and before compensation. Older plans lacking the independent
probe or schema fingerprint require offline reconciliation.
Rollback imports approved SQL and gives the configured file adapter the
verified storage tree via {verified_storage}. The adapter must implement
{service_backup_mode} and must not run a second database backup/restore.
The persisted recovery plan binds the operation and native inventory.
The disposable fixture validates the integration; do not use its file
replacement script on customers.

The read API and mutation API use distinct environment tokens. A stop request
cancels the host context; uncertain external termination blocks automatic
rollback until the operator independently fences all writers.

The operation reconcile-forward command requires --ack-forward, a verified
release checkpoint, exact installed target versions and configured public
health probes. It does not replay migrations or restore old SQL. The
prune-staging command defaults to dry run and never removes unresolved,
current, reconciled, or unbound workspaces, database backup directories or
journal history.

Copy capacity admission protects a small reserve on Linux but is not a
reservation or a complete update/restore space estimate. Git metadata and
streaming generation propagate cancellation; archive verification and all
external Docker processes still require further cancellation and fencing
validation. Go dependency vulnerability scanning is a release check, not
proof that the application or its PHP dependencies are vulnerability-free.

Production blockers remain: complete product adapters, product-specific vendor
build inputs and legacy dependency acceptance, full database-object reconciliation,
tenant-scoped organization backup/restore, self-update, real worker and
scheduler isolation, actual VM reboot/fault injection, and product acceptance.
Do not enable customer execution merely because the staging tests pass.

## Security and verification

The initial govulncheck run 47314869204 reported 15 reachable standard-library vulnerabilities on Go 1.26.4. The highest fixed version in the scanner output was Go 1.26.11; the module minimum is raised accordingly. All tests and the vulnerability scan must pass on the new revision. Native backup and recovery passed all nine synthetic integration jobs in staging run 47313995674 on 9bb5b8fc0c1f1948a15533bcaa2f6e83c17be6e0; that result does not certify later revisions or production installations.

## Additional recovery hardening

Operation-bound Docker service backups capture a bounded inventory of visible
tables, views, routines, triggers and events before and after the dump. New
snapshots bind this inventory into the completion-checked manifest. Before
SQL import, unexpected objects require controlled offline reconciliation;
after import, missing or extra objects also prevent successful recovery.
Do not automatically drop objects whose provenance is unknown. The inventory also fingerprints visible schema definitions, including columns,
indexes, constraints, views and routines. This does not prove complete privilege
visibility or all business data.
The account must have complete schema visibility and all writers must be
fenced. Older durable snapshots lacking an inventory require manual recovery.

Durable storage snapshots record ordinary Linux permission/ownership
metadata and empty directories. SQL artifacts remain private, and recovery
requires an operator-owned private snapshot. Excluded V1 storage paths
remain excluded. Special mode bits, ACLs and extended attributes are not
supported as deployment metadata; do not assume full metadata parity.
The private restore tree is not a live replacement of customer storage.

Archive verification and extraction now propagate cancellation through
compressed and decoded readers. Repeated verification of a nested archive
within extraction and redundant private-copy creation in signature inspection
were removed. Compensation stops after the first failed restore or source
version check and must not reopen traffic. Host process termination remains
insufficient evidence that a remote database command has stopped.

The original V1 ZIP (commit f9200cfb311f76b30a6cd804595daea63250e34d)
contains organization-specific export/restore predicates and shared-user
relations in api/handler.go. Their schema, ownership, tenant boundaries and
transaction semantics require product validation; do not deploy the legacy
interpolated SQL. The organization API, product-specific vendor acceptance,
production adapter inventory, toolbox self-replacement, and real reboot/
persistence fault tests remain release blockers. No customer deployment is
authorized by this revision.

A journal persistence error retains the operation lock and prevents further
automatic compensation. Resolve storage faults and reconcile the operation
and writer state offline before clearing the lock. The filesystem publication
failure regression is not a real reboot or power-loss durability test.

Public health: when any affected component has a configured public-health-check, all affected components must have one before execution. These read-only literal-argument probes now run after traffic release, before success is recorded, and after successful compensation. Failure after release preserves the failed journal and requires forward reconciliation, never destructive SQL rollback. Existing lab configs without public probes retain their prior behavior and cannot demonstrate public production readiness.

Retention guard: workspace cleanup now preserves operation-bound recovery metadata whenever a native durable snapshot was configured. The database/source-version binding must not disappear while a native snapshot may still exist, even if its volume is temporarily unavailable. Native backup deletion remains a separate operator-reviewed retention task; workspace pruning cannot authorize it.

## Final review hardening

`TOOLBOX_UPDATE_TIMEOUT_SECONDS` (default 1500, max 86400) configures the API update deadline. `TOOLBOX_MIN_FREE_SPACE_MIB` optionally imposes an admission floor on state, temp and native backup volumes; SQL and storage restore additionally check their actual copy sizes. This is not a reservation or complete estimate of Docker image, database growth or live adapter disk demand. Tenant snapshot limits are configurable in `TOOLBOX_ORGANIZATION_JSON` (`max_snapshot_mib` up to 256, `max_rows` up to 1000000); review RAM because the format is still in memory. Stable directly scoped parent payloads with unchanged keys and approved unchanged children can use transactional UPDATE rather than deleting the parent. Shared, trigger-bearing or unproven relationships remain blocked.

Optional `<component>.schema-reconcile` is a trusted, deployment-specific reverse migration hook, persisted in the recovery plan. It runs only if the verified snapshot inventory detects unexpected objects, with writer fence checks before/after and another inventory check before SQL import. Configure it only to undo objects proven to belong to the update. Unknown object deletion remains forbidden by default. This is not automatic migration ownership detection.

`operation prune-native --keep 3 --older-than 168h` lists eligible verified successful archived native snapshots, preserving at least three per component and all active/unresolved backups and recovery metadata. `--apply --ack-retention` is an explicit operator action, not scheduled automatic deletion. Never invoke against real customer data until the retention policy and restoration copies are verified.

## R3 hardening (still staging-only)

Full update execution now requires a trusted signing key by default. `TOOLBOX_ALLOW_UNSIGNED_LAB=true` is an explicit exception limited to adapter-only isolated fixtures, incompatible with host roots, native backup and strict acceptance. `TOOLBOX_REQUIRE_DEPLOYMENT_CHECKS=true` requires signed Linux execution, public probes for all affected components, independent writer-fence checks, native application SQL/storage backups, and `TOOLBOX_INSTALLATION_ROOTS_JSON` for each changed component. Production file deployment and recovery use the authenticated source-bound archive internally. A changed Toolbox component additionally requires independently signed self-update artifacts and an independent CLI capability; the live API fails closed. Real external service, Docker, PHP and Composer adapters still require customer-host acceptance.

`TOOLBOX_RECOVERY_TIMEOUT_SECONDS` and `TOOLBOX_ORGANIZATION_TIMEOUT_SECONDS` configure recovery and tenant deadlines. `POST /patch` returns a reserved `operation_id` immediately on admission; poll `/state?version=...&operation_id=...` for the exact attempt. `legacy_http=1` opts into HTTP 500 for failed polling. GET mutations and legacy unsigned formats remain unsupported. Cancellation between steps is durably `cancelled` rather than assigning a fictitious failed step.

Strict schema reconciliation requires `TOOLBOX_MIGRATION_APPROVALS_JSON`: a map from component to `{from_version,to_version,objects}` with sorted, unique exact canonical inventory identifiers (e.g. `TABLE:BASE TABLE:...` with uppercase HEX name). The allowlist must be independently reviewed for that exact release pair; unknown extra objects and preexisting-object approvals are rejected before invoking any hook. An approved hook must still prove that extra objects were removed and the restored inventory matches. No automatic discovery of migration ownership is claimed.

`organization reconcile <organization-id> <backup|restore> <operation-id> --ack-offline` verifies exact backup publication or compares current tenant rows with the desired and safety snapshots. It never writes SQL data. Stop old workers and establish offline writer safety; clear only a verified stale lock using the existing recovery procedure before reconciling. New full/tenant/self-update operations refuse unresolved tenant receipts even after stale-lock clearance. Mixed or unknown states remain blocked.

SQL import failure attempts bounded cleanup of only the uniquely labelled ephemeral import container and continues to report uncertain termination. A fresh writer-fence check is required before installing restored storage. Real service fencing, full tenant trigger/shared data semantics, integrated self-update crash/reboot execution and end-to-end Baadbaan adapters remain acceptance blockers until demonstrated on the recoverable test machine.
