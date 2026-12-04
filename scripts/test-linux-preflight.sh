#!/usr/bin/env bash
# End-to-end, read-only CLI + HTTP preflight test on an Ubuntu amd64 LAB.
# It creates a separate temporary Git repository and does not modify
# customer installations, databases, services, or Docker containers.
set -Eeuo pipefail

for command in git curl; do
  if ! command -v "$command" >/dev/null 2>&1; then
    echo "Missing required command: $command" >&2
    exit 1
  fi
done

if [[ ! -f /etc/os-release ]]; then
  echo "This test requires an Ubuntu Linux host" >&2; exit 1
fi
# shellcheck disable=SC1091
source /etc/os-release
if [[ "${ID:-}" != ubuntu || "$(uname -m)" != x86_64 ]]; then
  echo "Requires Ubuntu/amd64; found ${ID:-unknown}/$(uname -m)" >&2
  exit 1
fi

workdir="$(mktemp -d /tmp/toolbox-preflight-e2e-XXXXXXXX)"
server_pid=""
cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf -- "$workdir"
}
trap cleanup EXIT

echo "[setup] Preparing standalone Linux CLI/API executable"
if [[ -n "${TOOLBOX_LAB_BINARY:-}" ]]; then
  if [[ ! -f "$TOOLBOX_LAB_BINARY" ]]; then
    echo "Missing TOOLBOX_LAB_BINARY file: $TOOLBOX_LAB_BINARY" >&2
    exit 1
  fi
  cp -- "$TOOLBOX_LAB_BINARY" "$workdir/update-toolbox"
  chmod 700 "$workdir/update-toolbox"
else
  if ! command -v go >/dev/null 2>&1; then
    echo "Go missing in WSL: build on Windows with GOOS=linux GOARCH=amd64, then set TOOLBOX_LAB_BINARY" >&2
    exit 1
  fi
  go build -o "$workdir/update-toolbox" .
fi
if ! "$workdir/update-toolbox" version >/dev/null; then
  echo "The supplied executable cannot run on this Linux host" >&2
  exit 1
fi

mkdir -p "$workdir/repository"
(
 cd "$workdir/repository"
 git init -q
 git config user.name "Toolbox Lab"
 git config user.email "toolbox-lab@example.invalid"
 printf 'old\n' > service.txt
 git add service.txt
 git commit -qm "first release"
 git tag v1.0.0
 printf 'new\n' > service.txt
 git add service.txt
 git commit -qm "second release"
 git tag v1.1.0
)

cat > "$workdir/package.json" <<'JSON'
[
  {
    "version": "1.0.0",
    "package_version": {
      "baadbaan": "v1.0.0",
      "technical": "1.0.0",
      "docker": "1.0.0",
      "toolbox": "1.0.0",
      "discovery": "1.0.0"
    }
  },
  {
    "version": "1.1.0",
    "package_version": {
      "baadbaan": "v1.1.0",
      "technical": "1.0.0",
      "docker": "1.0.0",
      "toolbox": "1.0.0",
      "discovery": "1.0.0"
    }
  }
]
JSON
cat > "$workdir/runtime.json" <<'JSON'
{"target":{"os":"linux","arch":"amd64","family":"debian","distro":"ubuntu"},"backup_dir":"/tmp","max_parallel":1}
JSON
printf 'v1.0.0\n' > "$workdir/installed-version.txt"

echo "[1/6] Building a V1-release-based Ubuntu bundle"
"$workdir/update-toolbox" patch bundle-create "$workdir/package.json" \
  --repo-baadbaan "$workdir/repository" \
  --config "$workdir/runtime.json" \
  --output "$workdir/bundle.tar.gz"

echo "[2/6] Verifying nested bundle content + host"
"$workdir/update-toolbox" patch bundle-verify "$workdir/bundle.tar.gz"
"$workdir/update-toolbox" patch bundle-target-check "$workdir/bundle.tar.gz"

echo "[3/6] Positive CLI preflight (installed v1.0.0)"
"$workdir/update-toolbox" patch bundle-preflight "$workdir/bundle.tar.gz" \
  --version-file "baadbaan=$workdir/installed-version.txt" \
  > "$workdir/cli-result.json"
grep -q '"allowed":true' "$workdir/cli-result.json"

echo "[4/6] Starting read-only API on loopback"
# random local-only test token, not reused or printed
TOOLBOX_API_TOKEN="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')"
export TOOLBOX_API_TOKEN
# Use a dedicated loopback port; no customer API ports are modified.
port="${TOOLBOX_LAB_PORT:-18089}"
python3 - "$workdir" <<'PY'
import json, pathlib, sys
root = pathlib.Path(sys.argv[1])
config = json.loads((root / "runtime.json").read_text())
config.update(bundle_root=str(root), version_files={"baadbaan": str(root / "installed-version.txt")})
(root / "api-runtime.json").write_text(json.dumps(config))
PY
"$workdir/update-toolbox" serve --config "$workdir/api-runtime.json" --listen "127.0.0.1:$port" > "$workdir/server.log" 2>&1 &
server_pid="$!"
ready=0
for attempt in $(seq 1 50); do
  if curl --silent --fail --max-time 1 -H "Authorization: Bearer $TOOLBOX_API_TOKEN" \
    "http://127.0.0.1:$port/v1/health" >/dev/null; then
    ready=1
    break
  fi
  if ! kill -0 "$server_pid" 2>/dev/null; then
    cat "$workdir/server.log" >&2
    echo "API failed to start" >&2
    exit 1
  fi
  sleep 0.2
done
if [[ "$ready" != 1 ]]; then
  cat "$workdir/server.log" >&2
  echo "API did not become ready" >&2
  exit 1
fi

cat > "$workdir/request.json" <<JSON
{"bundle_path":"$workdir/bundle.tar.gz","version_files":{"baadbaan":"$workdir/installed-version.txt"}}
JSON
echo "[5/6] Positive HTTP preflight (expect HTTP 200)"
status="$(curl --silent --show-error --output "$workdir/api-result.json" \
  --write-out '%{http_code}' --max-time 30 \
  -X POST "http://127.0.0.1:$port/v1/preflight" \
  -H "Authorization: Bearer $TOOLBOX_API_TOKEN" \
  -H 'Content-Type: application/json' --data-binary "@$workdir/request.json")"
if [[ "$status" != 200 ]] || ! grep -q '"allowed":true' "$workdir/api-result.json"; then
  cat "$workdir/api-result.json" >&2
  echo "Expected HTTP 200 and allowed=true, got $status" >&2
  exit 1
fi

echo "[6/6] Negative HTTP preflight (wrong installed version, expect HTTP 422)"
printf 'v1.1.0\n' > "$workdir/installed-version.txt"
status="$(curl --silent --show-error --output "$workdir/rejected.json" \
  --write-out '%{http_code}' --max-time 30 \
  -X POST "http://127.0.0.1:$port/v1/preflight" \
  -H "Authorization: Bearer $TOOLBOX_API_TOKEN" \
  -H 'Content-Type: application/json' --data-binary "@$workdir/request.json")"
if [[ "$status" != 422 ]] || ! grep -q '"code":"already_current"' "$workdir/rejected.json"; then
  cat "$workdir/rejected.json" >&2
  echo "Expected HTTP 422 for incompatible installed version, got $status" >&2
  exit 1
fi
echo "PASS: Ubuntu bundle, nested verification, CLI preflight, API 200 and API 422"
