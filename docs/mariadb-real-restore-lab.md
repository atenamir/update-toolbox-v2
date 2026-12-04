# Disposable MariaDB Dump/Restore integration test (Ubuntu WSL)

The real Docker integration test is opt-in. It **does not** target an existing Baadbaan container, compose file, port, or database.

## Prerequisites
- Docker Desktop Linux engine running; WSL Integration enabled for Ubuntu
- In Ubuntu: `docker version` shows Client and Server, and `docker compose version` works
- Windows Go compiler (1.26.4 or compatible) and Linux/amd64 WSL
- Project branch `feature/runtime-config-platform-foundation`

## Build the Linux test on Windows PowerShell
```powershell
cd C:\Users\Abshar\Desktop\update-toolbox\update-toolbox-v2
git switch feature/runtime-config-platform-foundation
git pull --ff-only origin feature/runtime-config-platform-foundation
$env:GOOS = "linux"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
go test -c -o dbbackup-linux.test ./internal/dbbackup
Remove-Item Env:GOOS
Remove-Item Env:GOARCH
Remove-Item Env:CGO_ENABLED
```

## Run one integration test in Ubuntu
```bash
cd /mnt/c/Users/Abshar/Desktop/update-toolbox/update-toolbox-v2
docker version
docker compose version
cp dbbackup-linux.test /tmp/dbbackup-linux.test
chmod 700 /tmp/dbbackup-linux.test
TOOLBOX_DB_INTEGRATION=1 /tmp/dbbackup-linux.test -test.run '^TestMariaDBDumpRestoreIntegration$' -test.v -test.timeout 6m
```

The test:
1. Creates a random Compose project with `mariadb:11.4`, **no published ports or persistent volumes**.
2. Waits for DB health, seeds two rows in `lab_source`, and creates empty `lab_restore`.
3. Calls **the real `dbbackup.Dump`** with `docker compose run ... mariadb-dump`.
4. Verifies its SQL digest and imports into the isolated `lab_restore` database.
5. Compares rows and tears down its **own** Compose project using `docker compose down --volumes --remove-orphans`.

First run may require Docker to pull the `mariadb:11.4` image. If image pull fails, inspect the exact output before changing network settings.

Do not run this test in a production context with broad Docker credentials. It uses disposable literal lab-only credentials; data in production still needs independent privacy and backup controls.

### Known boundaries
An integration pass proves a small SQL backup/restore round-trip, not consistent backups of live customer data, `storage/app`, Laravel application files, volumes, or a full update/rollback. This integration test uses separate source/restore databases on the same disposable server.
