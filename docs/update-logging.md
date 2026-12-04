# Support-facing Update Toolbox log

The shared application update path writes human-readable events for CLI, synchronous HTTP and asynchronous platform updates. On an installed Linux host it uses the V1 location:

    /var/www/html/baadbaan-docker/logs/supervisor/updatetoolbox.log

If that directory does not exist on an isolated test host, the default is STATE_DIR/updatetoolbox.log. In production deployment explicitly set TOOLBOX_LOG_FILE to the desired path. The directory must exist and be trusted (not group/world writable; no symlink traversal). The current log and lock file must be owned by the Toolbox service user, regular, singly linked, and not writable by group/others. Created files use mode 0640 subject to umask. Provision the directory and file ownership before launch; do not make a log directory world writable.

Environment overrides (or JSON fields log_file, log_max_size_mb, log_max_backups):
- TOOLBOX_LOG_FILE=/var/www/html/baadbaan-docker/logs/supervisor/updatetoolbox.log
- TOOLBOX_LOG_MAX_SIZE_MB=100 (1..1024)
- TOOLBOX_LOG_MAX_BACKUPS=5 (1..30)

Watch the live file using tail -F, not tail -f (rotation changes the inode). Rotation maintains .1 through .5 by default; a separate advisory lock serializes cooperating CLI/API writers. Do not configure an independent rotating writer on the same path or use this as a Supervisor stdout_logfile: the application already owns this file.

Progress counts successfully persisted journal steps. Preflight begins at zero, no fake timed increments, 100% is emitted only after the update returns successfully including lock release. Failed update and successful compensation are distinct. Step timings include backup and restore, and each workflow command reports exit code, output byte counts, time and a fixed diagnostic for known error categories. Raw stdout/stderr, arguments, SQL, tokens and passwords are intentionally excluded: arbitrary output cannot be safely redacted with certainty. Detailed service logs remain protected separately. The log does not claim to measure internal MariaDB percent.

The CLI renders the same lines to stderr (disable display with --progress=false); stdout retains machine-readable JSON. API retains the existing /state and operation status contract; no unauthenticated filesystem or log retrieval endpoint is added. A log failure at admission stops a new update; a later logging failure warns via stderr and never changes the journal or blocks compensation. Logs are operational presentation, not a crash-durable recovery journal.

Example:
    [INFO] [attempt-...] Patch extracting ...
    [INFO] [attempt-...] Patch extracted
    [INFO] [operation-id] baadbaan — Get backup and verify integrity ...
    [INFO] [operation-id] [=========---------------------] 30% (9/30 steps)
    [SUCCESS] [operation-id] Update process succeeded (42s)

Failures show ERROR and a specific reason (already-current, downgrade, patch extraction/authentication, failed stage, timeout), followed by Update process failed; no success or 100% for that attempt. Offline recovery also logs to the same file, falling back to stderr if unavailable.

Verify the actual V1 Supervisor directory and permissions on the Baadbaan test VM. This does not remove the production execution gate.

Authenticated API uploads rejected before execution produce a safe rejection event without logging the requested path. Native SQL/storage backup, storage restore and database restore have separate duration events. Interactive CLI success/error/warning lines are green/red/yellow; NO_COLOR disables ANSI colors, and redirected streams and the log file are plain text.

## Framed support view

The CLI renders a streaming blue-bordered table with a centered Update Toolbox V2 title, date/time including server UTC offset, level and event columns. Long messages wrap inside the frame; no screen clearing or cursor movement is used. ERROR/SUCCESS/WARN are red/green/yellow on an interactive terminal. Redirected output is framed ASCII without ANSI. The persistent log retains one timestamped plain-text record with operation ID per event for tail -F, rotation and search. API response JSON is unchanged. The table is a CLI view, not a change to the Baadbaan web frontend.

Support staff can render API-triggered updates in the identical framed table without changing the persistent file or installing a new service:

    tail -n 100 -F /var/www/html/baadbaan-docker/logs/supervisor/updatetoolbox.log | update-toolbox logs

Use `cat ... | update-toolbox logs` for a completed log. This is a read-only standard-input formatter; file permissions remain enforced by the operating system. Each event in this view also includes its operation/attempt ID, so concurrent requests can be distinguished. The command does not expose a network log endpoint.
