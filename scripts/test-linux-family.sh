#!/usr/bin/env bash
# Test a real Linux binary, portable artifact and lab apply/recovery inside
# a disposable distro container. No product installations or customer data.
set -Eeuo pipefail
image="${1:?container image required}"
family="${2:?Linux family required}"
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$work/toolbox" .
mkdir -p "$work/repo" "$work/install"
(
  cd "$work/repo"
  git init -q
  git config user.name Fixture
  git config user.email fixture@example.invalid
  printf 'old\n' > app.txt
  git add app.txt
  git commit -qm old
  git tag v1.0.0
  printf 'new\n' > app.txt
  git add app.txt
  git commit -qm new
  git tag v1.1.0
)
cat > "$work/package.json" <<'JSON'
[
  {"version":"1.0.0","package_version":{"baadbaan":"v1.0.0","technical":"1.0.0","docker":"1.0.0","toolbox":"1.0.0","discovery":"1.0.0"}},
  {"version":"1.1.0","package_version":{"baadbaan":"v1.1.0","technical":"1.0.0","docker":"1.0.0","toolbox":"1.0.0","discovery":"1.0.0"}}
]
JSON
cat > "$work/runtime.json" <<'JSON'
{"target":{"os":"linux","arch":"amd64"},"backup_dir":"/tmp","max_parallel":1}
JSON
"$work/toolbox" patch bundle-create "$work/package.json" --repo-baadbaan "$work/repo" --config "$work/runtime.json" --output "$work/bundle.tar.gz"
tar -xzf "$work/bundle.tar.gz" -C "$work" components/baadbaan.tar.gz
printf 'old\n' > "$work/install/app.txt"
printf 'v1.0.0\n' > "$work/install/version.txt"
docker run --rm --network none --mount "type=bind,src=$work,dst=/fixture,readonly" \
  --env "EXPECTED_FAMILY=$family" --entrypoint /bin/sh "$image" -ec '
  /fixture/toolbox version
  mkdir -p /tmp/customer-fixture/baadbaan_new /tmp/customer-fixture/services/update-toolbox
  touch /tmp/customer-fixture/docker-compose.yml
  /fixture/toolbox init --root /tmp/customer-fixture --output /tmp/customer-fixture/runtime.json > /tmp/customer-fixture/discovery.json
  grep -q "\"ready_for_update\": false" /tmp/customer-fixture/discovery.json
  grep -q "\"family\": \"$EXPECTED_FAMILY\"" /tmp/customer-fixture/discovery.json
  /fixture/toolbox config --file /tmp/customer-fixture/runtime.json check-host
  if /fixture/toolbox init --root /tmp/customer-fixture --output /tmp/customer-fixture/runtime.json; then
    echo "existing config overwritten" >&2
    exit 1
  fi
  TOOLBOX_TARGET_OS=linux TOOLBOX_TARGET_ARCH=amd64 TOOLBOX_LINUX_FAMILY="$EXPECTED_FAMILY" /fixture/toolbox config check-host
  /fixture/toolbox patch bundle-target-check /fixture/bundle.tar.gz
  /fixture/toolbox patch bundle-preflight /fixture/bundle.tar.gz --version-file baadbaan=/fixture/install/version.txt
  result=$(/fixture/toolbox patch apply /fixture/components/baadbaan.tar.gz /fixture/install)
  updated=$(printf "%s\n" "$result" | sed -n "s/^Updated installation: //p")
  backup=$(printf "%s\n" "$result" | sed -n "s/^Backup: //p")
  test -n "$updated" && test -n "$backup"
  test "$(cat "$updated/app.txt")" = new
  test "$(cat "$updated/version.txt")" = v1.1.0
  recovered=$(/fixture/toolbox patch recover "$updated" "$backup" | sed -n "s/^Recovered installation: //p")
  test -n "$recovered"
  test "$(cat "$recovered/app.txt")" = old
  test "$(cat "$recovered/version.txt")" = v1.0.0
  test "$(cat /fixture/install/app.txt)" = old
  echo "PASS: Linux family $EXPECTED_FAMILY binary, target, preflight, apply, recovery"
'
