# Isolated integration fixture

Run `bash tests/e2e/db-smoke.sh` on a disposable Linux host with Docker Compose v2.
The script creates a unique Compose project with no exposed ports and synthetic data,
checks a MariaDB dump/import following an intentional migration error, and removes
only its own project and temporary files. Passwords are public lab-only values.
Never point this fixture at customer data.

This is an infrastructure smoke test, not a test of Toolbox's production executor
or rollback engine. The next acceptance tests must invoke the actual V2 binary
via CLI and API, use verified update artifacts, exercise all five components,
check filesystem and database restoration, and verify recovery after interruption.
MariaDB 11.4 is a lab baseline, not a statement of customer version compatibility.
