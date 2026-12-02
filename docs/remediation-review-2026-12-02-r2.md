# Update Toolbox V2 — remediation review checkpoint (2026-12-02)

**Scope:** existing feature branch, unmerged draft PR #5. This checkpoint reflects direct review of the supplied `update-toolbox-go-develop.zip` source and current V2 implementation. It is not approval for customer deployment.

## Implemented code fixes

- `internal/orchestrator/history.go`: successful execution journals are archived under a held exclusive lock to `history/<operation-id>.json`; failed/running/pending states stay blocked. Existing history is not overwritten; exact IDs and bounded validation protect reads.
- `internal/engine/engine.go`: successful predecessor can be archived; failed predecessor must be reconciled. A lock release failure is propagated instead of silently reporting success.
- `internal/dbbackup/dump.go`: SQL integrity metadata reads are bounded and opened file identity is checked; symlink/oversized cases have regression tests.
- `internal/patch/bundle_target_check.go`: bundle metadata verification and interpretation operate on one private copy, avoiding an original-path verify/reopen race.
- `internal/application/lab_workflow.go`: bundle and installed versions rechecked after acquiring operation lock; refuse incomplete V1 command workflow.
- `internal/application/operations.go`, `cmd/operation.go`, `internal/api/handler.go`: CLI and authenticated read-only HTTP API share the same operation current/history access.
- `internal/orchestrator/v1_parity.go` and `v1_coverage.go`: source-reviewed V1 per-component stage sequence for Baadbaan, Technical, Docker, Toolbox, Discovery; compare it to operator-defined JSON commands and flag missing coverage.
- The example `examples/workflows.host-linux.json` has V1-aligned names for *implemented command entries*. The example is **not** a complete V1 workflow and is not authorized for customer use.

## Source-reviewed V1 stage contracts

- **Baadbaan:** preserve vmanager, permissions, Git backup, DB backup, config clear, unpack, composer, config clear, migration, view clear, restore vmanager, config clear, config cache, permissions, restart.
- **Technical:** permissions, Git backup, DB backup, config clear, unpack, composer, config clear, migration, view clear, config clear, config cache, permissions, restart; skip if service directory missing.
- **Docker:** Git backup, unpack, Supervisor reload, then DockerDown after the affected components complete.
- **Toolbox:** Git backup and unpack (self-update lifecycle needs special restart/hand-off).
- **Discovery:** Git backup, unpack, restart; skip when service absent, and note V1 discovery backup was not complete.

## Unresolved critical work

- **Actual V1-grade host update/restore execution:** atomically publish file patches, reapply ownership, and orchestrate correct service migration/restarts; no enabled production mutable CLI/API endpoint yet.
- **Coordinated restore:** signed, source-bound, durable SQL plus storage/app plus code backup. WSL SQL restore drill is not customer-like Docker rollback.
- **Crash reconciliation:** interrupted step idempotency, operator-visible resolution, safe rerun/restore; archive-on-success alone is not crash recovery.
- **Provenance:** checksums do not authenticate a publisher; require artifact signatures and a trusted key distribution/revocation policy.
- **Service safety:** maintenance checkpoint for consistent SQL/storage state; disk-space, permissions, uptime, migration failure injection and verified staging restore.
- **API production operations:** authenticated authorization per action, durable job lifecycle and request idempotency. V1 used GET /patch and /state; V2 intentionally does not expose an unauthenticated mutating GET endpoint.

## CI test gates

Run the latest Windows/Linux `go test -count=1 ./...`, `go vet ./...`, Linux `go test -race`, and `gofmt` checks. A successful CI gate proves test outcomes for this code revision; it does not prove complete V1 parity or production readiness.

**Do not merge to develop without user approval.**
