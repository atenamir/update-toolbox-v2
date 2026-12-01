# Backup Engine — first guarded increment (2026-12-01)

## Verified V1 behavior
Inspected `update-toolbox-go-develop.zip`:
- `internal/baadbaan/backup.go`: `BackupDatabase` and archive `storage/app` plus SQL dump.
- `internal/technical/backup.go`: same two categories for technical risk.
- `internal/discovery/backup.go`: produces an empty gzip placeholder (no valid service snapshot).
- `scripts/backup/backup.go`: runs existing baadbaan and optional technical backup concurrently; discovery was commented out.
- `utils/db.go`: DB dump uses a Docker Compose-run DB client.

These are historical behaviors, not proof the old implementation was safe or complete.

## V2 current implementation
`patch.CreateBackupAt` is a **patch-level** backup of pre-existing modified/deleted files only. It is not a full service backup. It writes:
- `manifest.json`: the patch file operations
- `files/<relative-path>`: original content for M/D files
- `integrity.json`: SHA-256 and length of each copied file, and manifest SHA-256

`patch.VerifyBackupIntegrity` checks the manifest, expected file list, file sizes, hashes, and symlinks. `RecoverPatchToCopy` now requires this integrity index and refuses missing or corrupted backups before writing any recovery copy. Backups produced by older V2 revisions without `integrity.json` are **not** accepted by this recovery path.

The hashes are for accidental corruption detection; a party allowed to modify both backup files and integrity index can forge them. There is no signature, trusted external digest, filesystem snapshot, DB-consistency guarantee, or live rollback yet.

## Next stages (not implemented)
1. Read-only inventory of allowed service data paths and DB engine/container details; resolve per-component scope.
2. Safe streaming database dump with exit status validation, consistent transaction settings, size/digest checks, no secrets in logs; test with disposable MariaDB.
3. Snapshot `storage/app` and any necessary persistent volumes; ensure symlink/special-file protection and storage capacity.
4. Durable job ID, exclusive lock, atomic completion marker and retention.
5. Restore drills with database and file snapshots on a disposable environment. Only then integrate with apply/rollback.

**Never run against a customer server until real-world backups, restore drills, and authorization are validated.**

## Run tests
```powershell
go test -count=1 ./internal/patch/...
go test -count=1 ./...
```
For Linux environment the existing `scripts/test-linux-preflight.sh` exercises read-only bundle preflight (not service backup).
