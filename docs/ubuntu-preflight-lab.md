# Ubuntu / WSL positive API preflight lab

The script `scripts/test-linux-preflight.sh` exercises the **current V2
read-only preflight** end-to-end on an **Ubuntu/amd64** host.

It creates a temporary Git repository under `/tmp` with tags
`v1.0.0` and `v1.1.0`, a V1-compatible `package.json` history with
only Baadbaan changed, a platform-targeted multi-component bundle and a
version file. It then verifies the bundle and OS, checks CLI preflight,
starts the authenticated API on `127.0.0.1:18089`, checks successful
HTTP 200 preflight, changes only the temporary version file, and checks
HTTP 422 refusal. Cleanup deletes the temporary lab data and terminates
the standalone test API server.

**Prerequisites:** Ubuntu x86_64 / amd64 (WSL2 Ubuntu is fine), Go version
compatible with `go.mod`, Git and Curl. No production service/DB/Docker
management is attempted by the script. It does not test the live installer.

On Windows, within your existing VS Code repository, **after checking for
uncommitted changes**, switch/pull the working feature branch first:

```powershell
git switch feature/runtime-config-platform-foundation
git pull --ff-only origin feature/runtime-config-platform-foundation
```

Open an Ubuntu WSL terminal (or connect to an isolated Ubuntu VM), then
change directory to the mounted repository:

```bash
cd /mnt/c/Users/Abshar/Desktop/update-toolbox/update-toolbox-v2
go version
git --version
curl --version
bash scripts/test-linux-preflight.sh
```

Running on actual Ubuntu WSL is still **a lab check**, not evidence that
customer Ubuntu/RHEL infrastructure is production-ready. The test only
checks bundle generation and read-only preflight. Backup, migration,
service restart, concurrency, persistent state, authenticity signatures,
and production rollback are separate milestones.

If port 18089 is occupied, set `TOOLBOX_LAB_PORT` to an unused loopback
port before running. Never run this script on a customer machine.
