# Lab execution journal and exclusive lock

Scope: **local, read/write-free update-engine foundation**. This implementation persists *observations* of the existing orchestrator state machine. It does NOT run updates, migrations, backup commands, database recovery, rollback or customer actions. No CLI/HTTP endpoint calls it.

## Interfaces

- `NewJournalWorkspace()`: creates an OS temp private workspace for **labs only**.
- `OpenJournal(absoluteDirectory)`: requires an existing real directory, with 0700 permissions on Unix.
- `journal.Acquire()`: exclusive create-only `operation.lock` lock. If it already exists, fail closed. Do not remove stale files automatically.
- `NewOperationID()`: creates a random operation identifier.
- `journal.Save(lock, operationID, manager.Snapshot())`: verifies ownership of its active lock; checks supported state transitions/step status fields; writes a bounded (1 MiB) private state JSON file through a temporary file + fsync + rename; fsyncs parent directory where supported.
- `journal.Load()`: strict JSON read of bounded persisted state, no automatic continuation.
- `lock.Release()`: checks identity before removing its lock; the caller must explicitly release on normal shutdown.

## Tests

`internal/orchestrator/journal_test.go` tests reopening across instances, saving running/failed/completed states, rejecting corrupt/oversized journals and invalid transitions, exclusive locking, stale lock behavior, protection from replaced locks, and lock requirement on writes.

Windows PowerShell:

```powershell
cd C:\Users\Abshar\Desktop\update-toolbox\update-toolbox-v2
git status --short
git switch feature/runtime-config-platform-foundation
git pull --ff-only origin feature/runtime-config-platform-foundation
gofmt -w internal/orchestrator/journal.go internal/orchestrator/lock.go internal/orchestrator/journal_test.go
go test -count=1 ./internal/orchestrator
go test -count=1 ./...
go vet ./...
git diff --check
```

Only commit expected local formatting changes after inspecting the diff.

## Risk boundaries

- Save explicitly requires a held lock, but **a transition in the existing in-memory StateManager and the subsequent Save are not an atomic transaction**. Real executor must choose write-ahead and idempotent step semantics.
- Lock files may remain after a crash. This is intentional and **must not** be auto-removed: first determine if an operation is alive, reconcile durable journal, and follow an operator-approved recovery procedure.
- A simple exclusive lock file requires a trusted local filesystem. Do not treat it as an automatic distributed lock on network mounts or against a malicious local administrator.
- The lab workspace uses the operating system temporary area, **not durable operational storage**. Directory fsync is skipped on Windows and OS/filesystem durability varies.
- Journal JSON includes step failure messages, so secrets must never enter `FailStep` or persisted messages. Error redaction is still required in real runners.
- There is no binding yet to a signed immutable bundle, customer service inventory, migration policy, backup snapshot, or execution idempotency.
- **Not production-ready.** Do not merge to `develop` or run against customer infrastructure without approval and additional safeguards.
