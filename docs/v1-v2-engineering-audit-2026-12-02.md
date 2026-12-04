# Update Toolbox V1 -> V2 engineering audit (2026-12-02)

**Scope and evidence**: inspected supplied `update-toolbox-go-develop.zip` (V1) and current GitHub branch `feature/runtime-config-platform-foundation` (V2), primarily the V1 scripts and service backup/update/restore operations, V1 `utils/db.go`, V2 Cobra CLI, bundle builder/verifiers, preflight/API, file backup/recovery, orchestration, native/Docker MariaDB dump and tests. This is a **source review, not a proof of zero defects**. V2 full test suite and race, fuzz and production restore drills were not executed as part of this review; prior user-reported passes were confined to lab-specific suites.

## Executive outcome
**FAIL production readiness / FAIL full V1 feature parity**. Keep the existing feature branch unmerged. V2 has a credible safe laboratory foundation (package verification, OS-compatibility check, installed-version preflight, file-copy patch lab, native MariaDB dump/restore lab); it is not a functional, safe replacement for the V1 customer update and restore workflow yet.

## Concrete source-to-source behavior
| V1 verified code | V2 present | Gap |
| --- | --- | --- |
| Release history `package.json` and five components Baadbaan, Technical, Docker, Toolbox, Discovery | `internal/patch/manifest.go`, `components.go`, `bundle.go` | Largely represented for package-building; test exact customer release history and tags |
| V1 per-component update: file deployment, Laravel config cache/clear, composer autoload, DB migrate, file permissions, service restart | `orchestrator/plan.go` is read-only dry-run; `ApplyPatchToCopy` mutates **lab copy** only | No production update executor, command sequencing, crash recovery or safety state |
| V1 Baadbaan/Technical backup: service DB dump + `storage/app` archive, with exclusions | `dbbackup.Dump` (Docker) and `NativeDump` (WSL lab), `patch.CreateBackup` (only changed code files) | No coordinated, complete service snapshot; no consistent recovery of SQL+storage |
| V1 restore: extract service archive, restore DB, restore code and branch, permissions | `RecoverPatchToCopy` only restores changed lab files | No service restore or DB recovery linked to an update |
| V1 Docker service handling / special `DockerDown`; Toolbox self-update; Discovery update but Discovery backup commented out | Dry-run `ActionDockerDown`, generic component archive plans | Not implemented; verify exact ordering/dependency behavior before execution |
| V1 CLI and HTTP update/backup/restore APIs | V2 Cobra + authenticated read-only `/v1/preflight` | Correct intentional safety restriction, but not feature parity |

### P0 blockers (before any customer use)
1. **No production execution path**. `internal/orchestrator` only builds steps and keeps in-memory state, `cmd/apply.go` calls `ApplyPatchToCopy`; no actual execution coordinator, durable state, locks, restart control, migrations, or recovery. A bundle preflight is not a completed update.
2. **No complete service snapshot**. SQL dump primitives and changed-file backup do not cover the same V1 service state (`storage/app` plus SQL), let alone transaction/DDL boundaries, volume/permission metadata or reliable restore drills. Native mode uses WSL-local root socket; it cannot silently replace the V1 Compose database authentication/host settings.
3. **No artifact provenance/authenticity**. SHA256 stored inside the archive detects some corruption, but an attacker capable of replacing an archive can update its hashes. Define signed release manifest/artifact, trusted keys and immutable snapshot/verification immediately before any mutation.
4. **No crash-safe coordinated recovery**. In-memory step statuses cannot restart after process/server failure. Need persisted journal + exclusive lock + idempotent step semantics, update/DB backup atomic completion markers, and verified restores before applying changes.
5. **Untrusted caller-selected version file paths and bundle path in API preflight**. `internal/api/handler.go` + `internal/application/preflight.go` accept arbitrary disk paths; even with bearer token/loopback, this is a local-file access and sensitive-error exposure surface. Lock to approved inventories and snapshotted bundle paths before expanding the API.

### P1 code quality and correctness findings
6. **Backup-integrity verification TOCTOU**. `VerifyBackupIntegrity` reads `manifest.json` to parse and separately opens it to hash. `RecoverPatchToCopy` reads the manifest again after verification. Concurrent mutation/symlink swaps could change bytes between checks. Hold immutable/restricted snapshots or verify digest of the *same byte buffer* that is parsed, and never trust a second read of mutable files for recovery.
7. **Unbounded metadata read / trust of backup index**. `root.ReadFile("integrity.json")` has no explicit maximum; index size, hashes, uniqueness/ordering and zero/negative lengths should be strictly validated. A checksum stored beside contents is not an authenticity guarantee.
8. **Database dump duplicated logic**. `dbbackup/dump.go` and `dbbackup/native.go` duplicate temp-folder construction, hash+size index creation, fsync, cleanup, and validation; factor out a single `dumpToVerifiedArtifact(ctx, commandSpec)` that accepts a safe argv/environment/runner. Keep Docker and Native adapters small.
9. **Dump result semantic validation insufficient**. Exit status zero + nonempty bytes + SHA256 != importable SQL. Need disposable restore test per supported MariaDB version, complete-option/privilege and definer/routine/trigger validation, and concurrency/DDL assessment.
10. **Style/maintainability**. Some newer Go files have compressed one-line declarations, inconsistent indentation, excessive decorative comments and repeated allowlists. Run `gofmt` on all `.go`, `go vet`, `go test -race` on Linux, `staticcheck`, then simplify helpers and consolidate policy constants. DRY should target shared *mechanics*, not collapse distinct service/domain behaviors prematurely.
11. **OS targeting and workflow policy separate from authorization**. Target metadata and version ancestry are useful gates, but not proof that each customer has required DB grants, permissions, free space, compatible Docker Compose version, PHP/Laravel runtime, backups and maintenance window.
12. **Customer data/backup lifecycle**. Backups in private `/tmp` are volatile on reboot/cleanup and currently lack capacity checks, encryption at rest, retention, authenticated storage or successful-recovery record. Policy restriction to `/tmp` alone doesn't guarantee durability.

### V1 flaws not to preserve literally
- `scripts/update/update.go` and `scripts/backup/backup.go`: complex goroutine/unbuffered error channel orchestration risks blocked sends on early exits; replace with bounded context-aware workers and durable job states.
- `internal/baadbaan/backup.go` tar subprocess tolerates `exit status 2` and invokes shell interpolation; fail closed and use argument vectors.
- `scripts/backup/backup.go` creation/permissions and branch/archive behavior require safer validation, error propagation and file permissions.
- `internal/discovery/backup.go` creates an empty gzip placeholder (and is not in active backup list): don't treat it as a valid Discovery snapshot.
- `utils/db.go` uses `strings.Fields` to construct a command string; preserve functionality but not unsafe parsing/escaping behavior.

### Practical remediation plan
**Gate A, correctness and cleanliness**: test all V2 packages on Windows and cross-compiled Linux; `gofmt`, vet, race tests, simplify duplicated dump artifact logic; add corruption and symlink and concurrent-mutation tests.

**Gate B, customer-compatible service backup**: explicit component inventory from approved config (Baadbaan/Technical paths + the exact V1 `.env` per service), choose Docker/native strategy explicitly, copy `storage/app` with V1 exclusions, SQL+file joint manifest with SHA256/metadata and completion marker, verify recoverability by disposable restore.

**Gate C, execution**: pin authenticated immutable bundle; preflight + lock + disk/permissions/DB checks; backup checkpoint; apply changes; Laravel composer/artisan/permissions/service restart steps; verify and persist state after every step. Recovery policy for both files and schema changes must be established and drilled.

**Gate D, release**: E2E Ubuntu and target RHEL-family tests, representative customer-like synthetic environment and failure injection (disk full, DB auth failure, service restart failure, SIGKILL), external security review, staged rollout and approved operational runbook.

## Bottom line
No static code review can certify 'no issues.' At this point there are **known P0 and P1 issues** and important V1 functionality gaps. **Do not merge to develop or deploy to a customer** on the basis of the currently successful laboratory tests.
