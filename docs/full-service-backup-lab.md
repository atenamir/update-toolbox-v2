# Full service backup — V1-aligned laboratory foundation

The source of the V1 behavior is the supplied `update-toolbox-go-develop.zip`:

- `internal/baadbaan/backup.go`: calls `utils.BackupDatabase` and archives `storage/app` and the SQL output; the tar exclude list is `**/patches`, `**/versions`, `**/backup`, `support.txt`, `exp.txt`.
- `internal/technical/backup.go`: calls `utils.BackupDatabase` and archives `storage/app` and SQL with an empty exclusion list.
- V1 restore calls Docker/DB restore and changes live storage. **Those destructive shell cleanup commands are not copied** into V2.

## Implemented on feature/runtime-config-platform-foundation

`internal/servicebackup.Create(ctx, Request)` receives an already completed `dbbackup.Result` and an explicitly authorised absolute `storage/app` path. It verifies the DB dump, copies the SQL and application files into one private temporary snapshot and produces a sorted per-file manifest (SHA256/size/service/format), then verifies every declared file and rejects unexpected entries. Only `baadbaan` and `technical` are accepted.

Baadbaan excludes matching directories named `patches`, `versions`, `backup` at any depth and file names `support.txt`, `exp.txt`. Technical retains them; this is intentional V1 parity. Symlinks and special files are rejected; there is a bounded file count, total size, and manifest size. No tar shell interpolation is used.

`RestoreStorageToCopy(ctx, backupDir)` checks the snapshot and restores **only storage/app** into an independent temporary tree. It re-hashes copied files. It does NOT import SQL or modify an existing installation. Caller owns cleanup of the temporary directory.

### Test locally (Windows PowerShell)

```powershell
git switch feature/runtime-config-platform-foundation
git pull --ff-only origin feature/runtime-config-platform-foundation
gofmt -w internal/servicebackup
go test -count=1 ./internal/servicebackup
go test -count=1 ./...
go vet ./...
git diff --check
```

Unit tests check the V1 exclusions, Technical retains all fixture files, corrupted SQL, symlinks, undeclared files, isolated restore, and rejection of corrupted backup on restore.

### Still required before production

- **True end-to-end restore of SQL from this same service snapshot** into a disposable MariaDB database, with data comparison; no customer database restore functionality exists yet.
- **Consistency barrier**: SQL dump and `storage/app` are copied sequentially. An application writing between those points could create an inconsistent restore point. Need quiesce/maintenance checkpoint or equivalent justified service-specific method.
- **Persistent encrypted storage policy**: `/tmp` is temporary and not suitable as a durable backup location. Design disk space, retention, sensitive data policy and permissions.
- **Atomicity and crash recovery**: durable journal and lock, restore strategy for DB migrations, file permissions/ownership, schema/data consistency, outage failure injection.
- **Untrusted artifact authenticity**: checksums in an attacker-writable manifest are not signed authenticity.
- Version/platform/customer inventory binding, tests on deployment-family hosts, no live use or merge to develop without approval.

**This implementation is lab-only, and passing unit tests won't by itself prove a consistent, production-grade backup.**
