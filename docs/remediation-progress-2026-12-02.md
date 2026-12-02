# Remediation progress — 2026-12-02

This document tracks **incremental fixes** to the findings in `docs/v1-v2-engineering-audit-2026-12-02.md`. It does not certify production readiness or complete V1 parity.

## Implemented; awaiting developer test confirmation

1. **Backup metadata trust boundary — partial fix**
   - `patch.readVerifiedBackupManifest` reads `manifest.json` once and hashes the **same bytes it parses**, then returns the verified manifest to `RecoverPatchToCopy` without a second path read.
   - Added maximum sizes for `integrity.json` (16 MiB) and `manifest.json` (1 MiB), symlink/regular-file checks, index digest syntax and nonnegative size checks.
   - Added tests for oversized index, symlink manifest, and verified metadata reuse.
   - **Still open**: mutable backup file contents can be replaced during recovery; strong immutable snapshots, atomic state/journal, external authentication, and concurrency guards are necessary before live use.

2. **DRY on MariaDB dump artifact mechanics — refactor**
   - New `dbbackup.writeVerifiedDump` handles a shared tempfile lifecycle, streamed SQL, SHA256 metadata, fsync, cleanup, and post-write Verify.
   - `dbbackup.Dump` (Docker) and `dbbackup.NativeDump` (Unix-socket laboratory adapter) keep their different validated command/authentication strategies but use the shared writer.
   - The previous public `Dump`, `NativeDump`, `Verify` functions and archive layout remain.
   - **Still open**: database restore completeness, state retention, cross-process locks, service files and migrations, Docker platform version compatibility, and HTTPS/API inventory policies.

### Mandatory local test commands

Windows PowerShell from repo, after pulling the feature branch:

```powershell
gofmt -w internal/patch/backup_integrity.go internal/patch/backup_integrity_test.go internal/patch/recover.go internal/dbbackup/artifact.go internal/dbbackup/dump.go internal/dbbackup/native.go
go test -count=1 ./...
go vet ./...
git diff --check
```

Optional Linux test binary compiled on Windows for Ubuntu WSL:

```powershell
$env:GOOS="linux"
$env:GOARCH="amd64"
$env:CGO_ENABLED="0"
go test -c -o dbbackup-linux.test ./internal/dbbackup
Remove-Item Env:GOOS,Env:GOARCH,Env:CGO_ENABLED -ErrorAction SilentlyContinue
```

On Ubuntu WSL (lab-only):
```bash
cp dbbackup-linux.test /tmp/dbbackup-linux.test
chmod 755 /tmp/dbbackup-linux.test
/tmp/dbbackup-linux.test -test.v -test.run '^(TestDump|TestVerify|TestNativeDump)'
sudo env TOOLBOX_NATIVE_DB_INTEGRATION=1 /tmp/dbbackup-linux.test -test.run '^TestNativeMariaDBRestoreIntegration$' -test.v -test.timeout 2m
```

**Important:** do not merge and do not deploy until these tests are verified. No complete source-wide formatter/vet/test execution is claimed here.

## Next issues by dependency priority

- Snapshot DB plus `storage/app` and an independent restore drill, service-by-service with V1 equivalence confirmed.
- Durable state machine, execution locks, explicit authorization and authenticated immutable bundle.
- Implement and test Laravel/Compose apply, migrations, restarts and safe rollback policies.
- Validate API inventory path access and reduce sensitive error exposure.
- Failure-injection and concurrency tests, signed bundle trust, restore testing on customer-like isolated hosts.
