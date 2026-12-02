# Dockerized deployment boundaries — design note

The target Baadbaan platform runs via Docker Compose. Update Toolbox V2's successful native MariaDB restore drill on WSL does **not** make native Unix-socket DB access the production mechanism.

## Separation of responsibilities

- **Control plane**: Toolbox process/orchestrator handles verified bundles, preflight, operation state, journal, exclusive lock, and result reporting. It may run as a host process or a dedicated toolbox container, but execution must be intentional.
- **Database plane**: existing Docker Compose-based MariaDB adapter uses a one-off client for SQL backup. Customer-safe restore is not implemented. Do not rely on the lab-only WSL socket adapter on a Dockerized server.
- **Application data plane**: Baadbaan/Technical `storage/app` can be bind mounts or named Docker volumes. Resolve actual locations from a trusted deployment inventory. A `storage/app` path that is correct *inside PHP container* is not necessarily a path the host updater can see. Do not guess volume names or mount paths.
- **Durable operations**: journal/lock must live on a trusted, **persistent, shared local filesystem** seen by every competing update process. If the toolbox is containerized, bind-mount this host directory into the toolbox with appropriate ownership and permissions. Never put its authoritative journal in a container writable layer or `/tmp` that disappears on restart. If a separate host Toolbox and container Toolbox can act concurrently, both must coordinate on that same exclusive lock target.
- **Restart/redeploy**: Docker Compose operations must be scoped to approved project/service identities, never blanket `docker compose down` without carefully validated service effects. Container lifecycles must not delete Toolbox's own critical journal or backup.
- **SQL+storage consistency**: quiesce application writes with an explicit maintenance barrier or documented database/filesystem consistency procedure before taking a joint backup; the current laboratory Create function does **not** guarantee this.

## Current implementation boundary

`internal/orchestrator/journal.go` and `lock.go` are lab primitives only; their `NewJournalWorkspace()` is deliberately ephemeral. Journal/lock are NOT wired into real Docker or service execution. The exclusive create-file approach is not a distributed lock and can be insufficient across differently configured mounts/network stores.

Windows development and testing exposed an OS-level difference: removing an open lock file is denied on Windows. The lab lock now closes the file first on Windows (with identity recheck), while Unix removes then closes the descriptor. The Unix replacement fixture is skipped on Windows and a cross-platform release/reacquire test has been added.

## Next engineering gates

1. Re-run local Windows orchestrator unit suite plus full tests and vet.
2. Build an explicit trusted **deployment inventory** for `baadbaan` and `technical`: Docker Compose file/project/service identities, DB connection, host bind/volume resolution, persisted journal path, storage/app paths, permission models.
3. Add a dedicated lab Docker Compose interaction adapter without touching real services. Confirm options from a customer-like Compose fixture.
4. Implement durable recovery reconciliation and a controlled maintenance checkpoint, then test restart/crash behavior.

No production update/restore or develop merge is approved or implied.
