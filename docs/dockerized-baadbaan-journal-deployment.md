# Dockerized Baadbaan: journal, lock, and backup deployment boundary

Baadbaan and Technical application services run through Docker Compose on the deployment host. This must be reflected in **production architecture**, but does not mean the toolbox process itself always runs in a container.

## Two supported deployment scenarios to design and verify (not enabled yet)

1. **Toolbox installed on the Linux host (V1-style operational service):** Journal and lock should live in an explicitly configured, access-controlled, persistent host directory. The toolbox talks to Docker Compose for DB dump and lifecycle operations. Do not locate the only journal in a container filesystem or in a runtime temp folder.
2. **Toolbox run as a container:** The journal and lock MUST use a shared, host-backed persistent bind mount or appropriate named volume, mounted at the same path for all toolbox instances. An ephemeral container layer, per-container `/tmp`, or separate anonymous volumes defeat crash recovery and mutual exclusion. All competing toolbox processes must coordinate on the **same local filesystem and lock file**. Separate hosts/nodes require a different distributed lock design.

Example **illustration only**, not a production-ready compose file:

```yaml
services:
  update-toolbox:
    volumes:
      - /var/lib/update-toolbox/state:/var/lib/update-toolbox/state
```

The host directory must be pre-created with matching numeric UID/GID ownership, restrictive permissions, and suitable backup/retention. The toolbox needs only the minimum required privileges. Docker socket mounting or privileged access grants substantial host control and needs explicit threat-model review.

## Operations and failure scenarios to test

- Toolbox process crashes while lock exists: journal persists; new execution **fails closed**; an operator reconciles the journal before removing a stale lock.
- Toolbox container is recreated: same journal/lock mount is visible, no automatic resumption.
- Two toolbox instances share the mount: only one can acquire the file lock (local filesystem assumptions apply).
- Host power failure: verify filesystem durability guarantees and explicit fsync behavior.
- MariaDB dump from Docker Compose and file snapshot should be tied to the same service-version and maintenance window. A native WSL socket test is not a substitute for Dockerized customer DB testing.
- Laravel migrations and storage writes need a coordinated maintenance checkpoint to produce a consistent restore point.

## Current implementation limit

`internal/orchestrator` only implements a **lab** `Journal` and exclusive-create file `OperationLock`. It does not configure or create a customer-facing persistent state directory; no production updater currently calls it. `runtimeconfig.BackupDir` currently defaults to/requires `/tmp` for Linux; do **not** use that volatile path for durable update state, and do not silently reuse the backup setting as an operation journal directory.

Windows local development: a Windows process usually cannot unlink a file held open in the manner that Linux can. The current lock code closes the handle before removing it on Windows; that resolves the observed local Windows cleanup failure but does not replace Linux-in-container/host integration testing. A release gap between close and unlink still needs scrutiny before production use.

## Decision gate before executor development

Determine *where the toolbox process actually runs in the target deployment*, not only where Baadbaan runs. Bind the execution state to an explicit shared persistent location and choose a trusted local filesystem. Then write automated container-recreate/concurrent-instance tests for that deployment topology. Do not enable a customer-facing update/restore command on the strength of the current lab journal.
