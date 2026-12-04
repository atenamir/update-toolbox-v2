# V2 runtime foundation (initial milestone)

**Status:** configuration and platform *model only*. This package is not yet wired to CLI commands, HTTP API, the bundle manifest, or real OS-specific update executors. No claim of production readiness is made.

- `runtimeconfig.Load(path)` reads strict JSON; `TOOLBOX_CONFIG` selects an alternate file.
- Supported environment overrides: `TOOLBOX_TARGET_OS`, `TOOLBOX_TARGET_ARCH`, `TOOLBOX_LINUX_DISTRO`, `TOOLBOX_BACKUP_DIR`, `TOOLBOX_MAX_PARALLEL`, and `TOOLBOX_COMMAND_<KEY>` for predefined executable keys (such as `TOOLBOX_COMMAND_COMPOSER`).
- `commands` are data: an executable and argument array, not arbitrary shell code or dynamic Cobra registrations. The CLI and API should call one application service; neither should execute config-supplied commands directly.
- `DetectHost()` detects host OS/architecture and Linux distribution from `/etc/os-release`. `Compatible()` validates an explicit target before applying anything.
- Linux customer-target backup root is `/tmp`. For each run, create a private subdirectory with mode 0700 and a unique operation identifier; never share one writable backup path between concurrent jobs.
- `max_parallel` (1..32) is a limit, not a scheduler. Actual workers need per-installation locks, cancellation, crash-safe state, and dependency-aware ordering before enabling concurrency.
- Current `Default()` is intended for local development. Package build targets must be specified explicitly (OS/architecture/distribution), not inferred from the build machine.
- OS target validation does not make workflows cross-platform. Linux distributions, Windows Server, BSD, Solaris and AIX each need supported adapters, package formats, and CI/integration verification.
- Existing V2 `--allow-unordered-version` flag is misleading because unordered transitions are refused. Never enable downgrade or unordered version application.
- Backups in `/tmp` are temporary and can be removed by the OS. Before customer rollout, document retention, free-space requirements, crash recovery, and a durable recovery strategy consistent with the temporary-backup requirement.

## Go checks

```sh
go test ./internal/runtimeconfig
go test -race ./...  # on supported Go platform with cgo configured
```

## Linux distro families (initial supported detection)

The host probe reads `/etc/os-release` (fallback: `/usr/lib/os-release`) without running shell commands. It records `ID`, `VERSION_ID`, and maps `ID` / `ID_LIKE` to a family:

| family | examples |
| --- | --- |
| debian | Ubuntu, Debian, Linux Mint |
| rhel | RHEL, Rocky Linux, AlmaLinux, Oracle Linux, Fedora, CentOS |
| suse | SLES, openSUSE |
| alpine | Alpine Linux |
| arch | Arch Linux, Manjaro |

Use `target.family` when a patch is genuinely portable across distributions in a family; use `target.distro` for distribution-specific builds. Exact distro constraints are never silently widened to family constraints. The `config check-host` Cobra command compares the configured target to the local host without installing anything.

**Not implemented yet:** the patch/bundle manifest does not carry target OS/arch/family/distro; the installation path does not yet invoke `Compatible()`; no Linux distribution adapters, automated package managers, or customer-specific workflows are connected. This is classification and validation groundwork, not a claim that V2 can install on all Linux systems.

## OS-targeted single-component patch (implemented in this PR, lab mode)

`PatchManifest.target` is an optional `{os, arch, family, distro}` record. `patch create --config examples/runtime.linux.json` or `TOOLBOX_CONFIG=...` binds the selected target into the archive. `ReadVerifiedPatchManifest` validates that target and `ApplyPatchToCopy` checks the current machine's OS/architecture/family/distribution **before copying installation data**. This only enforces patch targeting on the **single-component lab apply path**.

Legacy manifests with no target still validate so existing tests and development fixtures do not break. They MUST NOT be accepted by a future customer production installer. Multi-component bundle targeting, API, production install, and Linux adapters remain TODO. The CLI builder does not inspect a remote machine; target metadata reflects the explicitly selected configuration.
