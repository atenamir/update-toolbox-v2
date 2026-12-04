# Native MariaDB Dump -> Restore (WSL lab)

User verified a **manual** MariaDB dump and restore in Ubuntu WSL with the two records `Atena` and `Toolbox`. That manual result is independent of the Go adapter.

This adds `dbbackup.NativeDump(ctx, NativeRequest)`, which invokes the locally installed `mariadb-dump` executable via a Linux Unix socket, using the current OS user's DB permissions. The old Docker Compose `dbbackup.Dump` remains unchanged.

## Guardrails
- The native adapter accepts a validated database name and username; no arbitrary command strings, no remote TCP host and no explicit database password.
- Defaults to Unix-socket authentication (`--protocol=socket`), suitable for disposable WSL MariaDB environments where `sudo mariadb` works.
- Writes private `/tmp/toolbox-native-dbbackup-*/database.sql` plus `integrity.json`, with SHA256 and size verification. A failed/empty dump is removed.
- The adapter does **not** export a live CLI or HTTP backup command yet.
- The opt-in end-to-end integration test is guarded by `TOOLBOX_NATIVE_DB_INTEGRATION=1`, checks for a WSL kernel and root OS permissions, generates two random database names, seeds two rows, calls the real Go `NativeDump`, verifies SHA256, restores into another disposable database, compares both and drops only its two created databases.
- Since this modifies the local MariaDB instance, only run the opt-in test on **your own disposable WSL machine**, not a shared or customer server. The test only uses unique names but cannot guarantee isolation from a misconfigured MariaDB socket.
- The test runs with `sudo` because Ubuntu often configures local DB root with Unix socket authentication. Never run this as root on customer infrastructure.
- Hash verification detects corruption, not proof of transaction consistency or recoverability for arbitrary production databases. No complete `storage/app` backup or rollback exists.

## On Windows PowerShell, compile Linux test executable
```powershell
cd C:\Users\Abshar\Desktop\update-toolbox\update-toolbox-v2
git switch feature/runtime-config-platform-foundation
git pull --ff-only origin feature/runtime-config-platform-foundation
go test -count=1 ./...
$env:GOOS="linux"
$env:GOARCH="amd64"
$env:CGO_ENABLED="0"
go test -c -o dbbackup-linux.test ./internal/dbbackup
Remove-Item Env:GOOS
Remove-Item Env:GOARCH
Remove-Item Env:CGO_ENABLED
```

## In Ubuntu WSL, copy then run
```bash
cd /mnt/c/Users/Abshar/Desktop/update-toolbox/update-toolbox-v2
sudo service mariadb status
cp dbbackup-linux.test /tmp/dbbackup-linux.test
chmod 755 /tmp/dbbackup-linux.test
/tmp/dbbackup-linux.test -test.run '^TestNativeDump' -test.v
sudo env TOOLBOX_NATIVE_DB_INTEGRATION=1 /tmp/dbbackup-linux.test -test.run '^TestNativeMariaDBRestoreIntegration$' -test.v -test.timeout 2m
```

Expected last lines include `PASS native MariaDB Go Dump -> SHA256 Verify -> Restore` and `PASS`. Until observed, the integration test is **not** confirmed passing.

## Next
- Make a full service snapshot including `storage/app`, SQL, metadata, journal, and a restore drill.
- Define explicit runtime selection between native and Docker strategies based on approved service deployment and credentials; do not silently fall back.
- Test different MariaDB versions, privilege models and repeatability before production consideration.
