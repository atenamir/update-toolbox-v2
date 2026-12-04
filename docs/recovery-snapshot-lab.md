# Private recovery snapshot lab gate

Scope: **patch-level laboratory recovery**, not a production-ready coordinated database/service rollback.

- `RecoverPatchToCopy` calls `snapshotBackup` before using any backup metadata or payload.
- It makes a private directory in the OS temporary directory, copies regular files through `os.Root` handles, rejects links/special entries and unsafe relative paths, and enforces a 100,000-file/32 GiB cap.
- It verifies the **snapshot** using the existing `readVerifiedBackupManifest` (which checks manifest bytes, index and each changed/deleted backup file).
- Recovery uses only the snapshot's manifest and `files` tree, never the source backup after validation; the snapshot is automatically deleted on completion or failure.
- Copy-time changes of source metadata or files can fail closed via size checks or post-copy hashes; this is not a guarantee of transactional consistency among different files during a concurrent writer.
- Unit tests cover detached copies, rejection of tampered source and symlinks, preservation of original.
- Backup snapshot files may still be changed by privileged actors who can access the process's temporary area. Production still requires authenticated immutable artifacts, restrictive operational isolation, explicit durable backup locations, locking and state journaling.

## Local verification gate

```powershell
git switch feature/runtime-config-platform-foundation
git pull --ff-only origin feature/runtime-config-platform-foundation
gofmt -w internal/patch/backup_snapshot.go internal/patch/backup_snapshot_test.go internal/patch/recover.go
go test -count=1 ./internal/patch
go test -count=1 ./...
go vet ./...
git diff --check
```

If `gofmt` creates a diff, review and commit that expected formatting change separately. Do not merge to `develop` until tests pass and changes are reviewed.

## Follow-on items

- Validate file tree snapshot under concurrent writers and interrupted copy (failure injection).
- Build joint service backup (SQL dump + `storage/app`) with joint manifest, verification and isolated restore test.
- Add a durable operation journal/lock and authorization. No live updater or customer-facing recovery endpoint exists yet.
