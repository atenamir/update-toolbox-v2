# MariaDB dump foundation (2026-12-01)

## Verified V1 source behavior
Based on the supplied `update-toolbox-go-develop.zip`:
- `utils/db.go: BackupDatabase` reads `DB_HOST`, `DB_PORT`, `DB_DATABASE`, `DB_USERNAME`, `DB_PASSWORD` through the service config and invokes `docker-compose ... run --rm -e MYSQL_PWD baadbaan_db mariadb-dump`.
- `utils/commands.go: sqlDumpCommand` uses `mariadb-dump`, not Laravel Tinker.
- `internal/baadbaan/backup.go` adds `storage/app` and the SQL file to an archive. Technical has its own backup function.
- V1 has no `--single-transaction` in the full DB dump command; V2 opts into it for transactional-table consistency.

## New V2 laboratory primitive
`internal/dbbackup.Dump(ctx, Request)` on Linux:
- requires explicit absolute Compose YAML file and credentials, sourced by the caller from an approved service configuration; it **does not** read `.env` or attempt discovery automatically.
- executes `docker compose -f <file> run --rm -T -e MYSQL_PWD <service> mariadb-dump --single-transaction --quick ...` using an argument vector (no shell interpolation).
- writes streamed SQL to a private, unique `/tmp/toolbox-dbbackup-*/database.sql` directory and a SHA256/size `integrity.json`, with file sync and verification.
- cleans partial results on nonzero exit, empty output, or I/O errors; prevents direct password-in-argv and redacts it from bounded error output.
- exposes `Verify(directory)` as a read-only corruption check.
- includes tests using a fake `docker` program: **no real Docker/database is touched by unit tests**.

## Limitations — NOT production ready
- This is a package-level primitive, **not** wired into CLI, HTTP API, application Backup service, or live update orchestration.
- An empty or syntactically valid SQL file can still be unrestorable; a nonempty dump and SHA256 do not prove semantic completeness or database consistency.
- `--single-transaction` is suitable for transactional tables (e.g. InnoDB), not a consistency guarantee for concurrent DDL or nontransactional tables. Live consistency, grants, views, routines, triggers, and import behavior require integration testing.
- Password is in the environment of the Docker client/one-off process. Operators with privileged access to Docker can still inspect it. Do not log request structs or env.
- No `storage/app` snapshot, DB restore, encryption, key management, free-space precheck, transaction state, exclusive lock, or retention policy yet.
- The V1 `docker-compose` command and V2 `docker compose` plugin are not always interchangeable; compatibility must be tested with the real customer Compose file and MariaDB image in a disposable lab.

## Tests (Linux WSL, Go required to run unit tests there)
```bash
go test -count=1 ./internal/dbbackup/...
go test -count=1 ./...
```
Windows tests can also run and will skip Linux-only Docker lab fixtures. Until CI or a developer confirms the test output, treat implementation as unverified.

## Next
1. Add carefully scoped service inventory/credential loader without secrets in logs; no arbitrary command injection.
2. Run an actual Docker Compose + disposable MariaDB dump/restore integration test on Ubuntu.
3. Add the filesystem snapshot and bundle backup manifest; perform a complete restore drill.
4. Only then consider wiring into an authenticated, locking application service.
