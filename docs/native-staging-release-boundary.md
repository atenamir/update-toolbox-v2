# Native staging update integration and release boundary

This revision keeps the V1 operational component sequence but extends the
configured impact graph to affected unchanged services. They receive
maintenance, backup, internal-start, health and release stages, not patches.
Set affected_components from the actual deployment inventory.

For staging_native_service_backup, set staging_execution, a durable_backup_dir,
and trusted service inventory for every affected Baadbaan/Technical service.
Snapshot and database verification use the Go servicebackup implementation.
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

Production blockers remain: complete product adapters, vendor artifact
integration and legacy dependencies, full database-object reconciliation,
tenant-scoped organization backup/restore, self-update, real worker and
scheduler isolation, actual VM reboot/fault injection, and product acceptance.
Do not enable customer execution merely because the staging tests pass.

## Security and verification

The initial govulncheck run 47314869204 reported 15 reachable standard-library vulnerabilities on Go 1.26.4. The highest fixed version in the scanner output was Go 1.26.11; the module minimum is raised accordingly. All tests and the vulnerability scan must pass on the new revision. Native backup and recovery passed all nine synthetic integration jobs in staging run 47313995674 on 9bb5b8fc0c1f1948a15533bcaa2f6e83c17be6e0; that result does not certify later revisions or production installations.
