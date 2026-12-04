# Platform update contract (V2)

The Linux host API defaults to 127.0.0.1:9990 (V1 port). TOOLBOX_API_LISTEN overrides the address, and --listen takes precedence. Loopback and separate read/mutation bearer tokens remain mandatory; expose through an authorized TLS reverse proxy, not a public host bind. Stop V1 before binding V2 on the same port.

The current staging endpoint POST /v1/staging/update accepts JSON {"bundle_path":"/approved/upload/root/release.tar.gz"}. The platform must publish the bundle and its detached .sig under the approved bundle_root before calling it. It is synchronous; poll GET /v1/operations/current concurrently with the read token. A response includes operation_id, state, and progress (percent, completed_steps, total_steps, current_stage, status). Percent is completed persisted stages, not elapsed time. The CLI writes progress to stderr; JSON remains on stdout. --progress=false suppresses the display.

Errors contain machine-readable code: already_current, downgrade_forbidden, source_version_mismatch or update_rejected. A same-version or older target is rejected before mutation. Failed operations never claim successful progress.

V1 GET /patch?version=... starts a background task and GET /state?version=... polls filename-keyed state. V2 has a different signed bundle format and authenticated operation-ID contract. A frontend/API client migration or separately verified compatibility adapter is required; the default port alone is not wire compatibility. Full production execution remains gated.

Commands, arguments and timeouts can be supplied in TOOLBOX_COMMANDS_JSON; workflow order via TOOLBOX_WORKFLOWS_JSON. Other map overrides: TOOLBOX_VERSION_FILES_JSON, TOOLBOX_SERVICES_JSON, TOOLBOX_AFFECTED_COMPONENTS_JSON, TOOLBOX_PROTECTED_PATHS_JSON, TOOLBOX_ORGANIZATION_JSON. Scalars include TOOLBOX_DURABLE_BACKUP_DIR, TOOLBOX_BUNDLE_PUBLIC_KEY, TOOLBOX_STAGING_EXECUTION, TOOLBOX_STAGING_NATIVE_SERVICE_BACKUP and TOOLBOX_REQUIRE_BUNDLE_SIGNATURE. Values replace corresponding JSON fields; old TOOLBOX_COMMAND_<NAME> executable overrides are still supported. Never accept these environment settings from HTTP clients.

Customer bundle-create rejects non-Linux targets. Target OS and CPU architecture must match; optional distro or family narrows compatibility. Windows development/build is retained, Linux runtime acceptance still requires actual deployed component commands and infrastructure.

Native adapter executable overrides: TOOLBOX_GIT_BIN, TOOLBOX_DOCKER_BIN, TOOLBOX_CONTAINER_MARIADB_BIN, TOOLBOX_CONTAINER_MARIADB_DUMP_BIN and TOOLBOX_NATIVE_MARIADB_DUMP_BIN. Each is one executable, not a shell command string; the safety-related Git, Docker and SQL client flags remain controlled by the adapter. An ENV-only deployment may omit TOOLBOX_CONFIG when all required inventory is supplied; bundle creation still requires explicit target OS and architecture.
