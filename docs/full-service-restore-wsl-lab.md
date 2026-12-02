# Joint SQL + storage/app recovery drill on Ubuntu WSL

This is an opt-in, disposable lab check. It requires a working Ubuntu WSL installation, locally installed MariaDB server and client binaries, and Go cross compilation on Windows (as in the earlier native MariaDB lab).

## Behavior

- Creates **two uniquely named** scratch databases with random 16-character suffixes.
- Writes a small table with `Atena` and `Toolbox`.
- Prepares a separate `storage/app` lab fixture, including files excluded under Baadbaan V1 policy.
- Invokes Go's `dbbackup.NativeDump` for the scratch database.
- Invokes Go's `servicebackup.Create` to combine the verified SQL and application data in a single private, hashed snapshot.
- Deletes the original standalone SQL dump after the joint snapshot to prove it is self-contained.
- Verifies the joint snapshot, restores application data into a private directory, imports SQL **from that same snapshot** into the second scratch database, and compares restored contents.
- Cleans up the newly created databases and private file fixtures. It does not import into the source database.

**Scope warning**: this validates a simple lab restore, not SQL/storage consistency under concurrent application writes, all MariaDB objects/users/routines, production durability, live recovery, or V1 update correctness.

## Build with PowerShell (Windows)

```powershell
cd C:\Users\Abshar\Desktop\update-toolbox\update-toolbox-v2
git status --short
git switch feature/runtime-config-platform-foundation
git pull --ff-only origin feature/runtime-config-platform-foundation

gofmt -w internal/servicebackup
go test -count=1 ./internal/servicebackup
go test -count=1 ./...
go vet ./...

$env:GOOS="linux"
$env:GOARCH="amd64"
$env:CGO_ENABLED="0"
go test -c -o servicebackup-linux.test ./internal/servicebackup
Remove-Item Env:GOOS,Env:GOARCH,Env:CGO_ENABLED -ErrorAction SilentlyContinue
```

The opt-in test will show SKIP during normal `go test` unless the environment variable is explicitly enabled.

## Run in disposable Ubuntu WSL

```bash
cd /mnt/c/Users/Abshar/Desktop/update-toolbox/update-toolbox-v2
cp servicebackup-linux.test /tmp/servicebackup-linux.test
chmod 755 /tmp/servicebackup-linux.test
file /tmp/servicebackup-linux.test
sudo service mariadb status
sudo env TOOLBOX_SERVICE_BACKUP_INTEGRATION=1 /tmp/servicebackup-linux.test -test.run '^TestServiceBackupNativeRestoreIntegration$' -test.v -test.timeout 2m
```

Expected successful output includes:

```text
PASS service snapshot: native SQL -> joint manifest -> SQL restore + storage/app restore
--- PASS: TestServiceBackupNativeRestoreIntegration
PASS
```

Until the user reports a run without SKIP and with PASS, the integration is **not yet validated**.

Do not run the opt-in lab on an actual customer or shared server. Do not merge the feature branch into `develop` without approval.
