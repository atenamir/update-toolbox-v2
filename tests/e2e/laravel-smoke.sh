#!/usr/bin/env bash
# Real Laravel/Composer infrastructure fixture. No customer source or secrets.
set -euo pipefail
binary="$(realpath "${1:?toolbox binary required}")"
cd "$(dirname "${BASH_SOURCE[0]}")/laravel"
export LARAVEL_FIXTURE_ROOT="$(mktemp -d)"
project="toolbox-laravel-${RANDOM}-$$"
export LARAVEL_FIXTURE_IMAGE="${project}:local"
dc() { docker compose -p "$project" -f compose.yaml "$@"; }
cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    dc logs --tail=80 php || true
    dc exec -T php curl -sS -i http://127.0.0.1:8000/toolbox-fixture || true
  fi
  dc down --volumes --remove-orphans || true
  docker image rm "$LARAVEL_FIXTURE_IMAGE" >/dev/null 2>&1 || true
  # The fixture tree is created only for this run; containers may own files.
  docker run --rm -v "$LARAVEL_FIXTURE_ROOT:/cleanup" alpine:3.20 sh -c 'find /cleanup -mindepth 1 -delete' || true
  rmdir "$LARAVEL_FIXTURE_ROOT" || true
}
trap cleanup EXIT
dc build php
dc up -d --wait --wait-timeout 180 db
dc run --rm --no-deps -T -w /fixture php composer create-project --no-interaction --no-scripts --no-plugins --no-dev --prefer-dist laravel/laravel app '^12.0'
app() { dc run --rm --no-deps -T php "$@"; }
app php -v
app composer --version
app sh -c 'cp .env.example .env && composer dump-autoload --no-interaction --no-scripts --no-plugins && php artisan package:discover && php artisan key:generate --force'
app php artisan --version
# Build a real Composer dependency update, then use the Go signed vendor
# artifact commands to prepare a target tree without network access.
mkdir -p "$LARAVEL_FIXTURE_ROOT/local-package/src"
cat > "$LARAVEL_FIXTURE_ROOT/local-package/composer.json" <<'JSON'
{"name":"fixture/probe","version":"1.0.0","autoload":{"psr-4":{"Fixture\\Probe\\":"src/"}}}
JSON
cat > "$LARAVEL_FIXTURE_ROOT/local-package/src/Version.php" <<'PHP'
<?php namespace Fixture\Probe; class Version { public static function value(): string { return "1.0.0"; } }
PHP
app composer config repositories.fixture path ../local-package
app env COMPOSER_MIRROR_PATH_REPOS=1 composer require fixture/probe:1.0.0 --no-scripts --no-plugins --no-interaction --update-no-dev
cp "$LARAVEL_FIXTURE_ROOT/app/composer.lock" "$LARAVEL_FIXTURE_ROOT/source.lock"
source_tree="$LARAVEL_FIXTURE_ROOT/prepared-source"
repo="$LARAVEL_FIXTURE_ROOT/release-repo"
mkdir "$source_tree" "$repo"
cp "$LARAVEL_FIXTURE_ROOT/app/composer.json" "$LARAVEL_FIXTURE_ROOT/app/composer.lock" "$source_tree/"
cp -R "$LARAVEL_FIXTURE_ROOT/app/vendor" "$source_tree/vendor"
printf 'v1.0.0\\n' > "$source_tree/version.txt"
cp "$source_tree/composer.json" "$source_tree/composer.lock" "$repo/"
git -C "$repo" init -q
git -C "$repo" config user.name Fixture
git -C "$repo" config user.email fixture@example.invalid
git -C "$repo" add .
git -C "$repo" commit -qm source
git -C "$repo" tag v1.0.0
sed -i 's/1\.0\.0/1.1.0/g' "$LARAVEL_FIXTURE_ROOT/local-package/composer.json" "$LARAVEL_FIXTURE_ROOT/local-package/src/Version.php"
app env COMPOSER_MIRROR_PATH_REPOS=1 composer require fixture/probe:1.1.0 --no-scripts --no-plugins --no-interaction --update-no-dev
public="$("$binary" patch signing-key-create "$LARAVEL_FIXTURE_ROOT/seed")"
"$binary" patch vendor-create "$LARAVEL_FIXTURE_ROOT/source.lock" "$LARAVEL_FIXTURE_ROOT/app" "$LARAVEL_FIXTURE_ROOT/vendor-artifact" --key "$LARAVEL_FIXTURE_ROOT/seed"
cp "$LARAVEL_FIXTURE_ROOT/app/composer.json" "$LARAVEL_FIXTURE_ROOT/app/composer.lock" "$repo/"
git -C "$repo" add .
git -C "$repo" commit -qm target
git -C "$repo" tag v1.1.0
printf '{"target":{"os":"linux","arch":"amd64","family":"debian"},"bundle_public_key":"%s","require_bundle_signature":true}\n' "$public" > "$LARAVEL_FIXTURE_ROOT/runtime.json"
cat > "$LARAVEL_FIXTURE_ROOT/releases.json" <<'JSON'
[{"version":"1.0","package_version":{"baadbaan":"v1.0.0","technical":"1","docker":"1","toolbox":"1","discovery":"1"}},{"version":"1.1","package_version":{"baadbaan":"v1.1.0","technical":"1","docker":"1","toolbox":"1","discovery":"1"}}]
JSON
bundle="$LARAVEL_FIXTURE_ROOT/with-vendor.tar.gz"
"$binary" patch bundle-create "$LARAVEL_FIXTURE_ROOT/releases.json" --config "$LARAVEL_FIXTURE_ROOT/runtime.json" --repo-baadbaan "$repo" --vendor-source-baadbaan "$source_tree" --vendor-baadbaan "$LARAVEL_FIXTURE_ROOT/vendor-artifact" --output "$bundle"
"$binary" patch bundle-sign "$bundle" --key "$LARAVEL_FIXTURE_ROOT/seed"
"$binary" patch bundle-signature-verify "$bundle" --public-key "$public"
tar -xOzf "$bundle" components/baadbaan.tar.gz > "$LARAVEL_FIXTURE_ROOT/component.tar.gz"
result="$("$binary" patch apply "$LARAVEL_FIXTURE_ROOT/component.tar.gz" "$source_tree")"
updated="$(printf '%s\n' "$result" | sed -n 's/^Updated installation: //p')"
backup="$(printf '%s\n' "$result" | sed -n 's/^Backup: //p')"
test -d "$updated"
test -d "$backup"
docker run --rm --network none -v "$updated:/app:ro" -w /app "$LARAVEL_FIXTURE_IMAGE" php -r 'require "vendor/autoload.php"; exit(\Fixture\Probe\Version::value() === "1.1.0" ? 0 : 1);'
recovery="$("$binary" patch recover "$updated" "$backup")"
restored="$(printf '%s\n' "$recovery" | sed -n 's/^Recovered installation: //p')"
test -d "$restored"
docker run --rm --network none -v "$restored:/app:ro" -w /app "$LARAVEL_FIXTURE_IMAGE" php -r 'require "vendor/autoload.php"; exit(\Fixture\Probe\Version::value() === "1.0.0" ? 0 : 1);'
rm -rf "$(dirname "$updated")" "$(dirname "$restored")" "$backup"
echo 'PASS: signed component bundle applies and recovers actual Composer dependency offline'
rm "$LARAVEL_FIXTURE_ROOT/seed"
verified="$("$binary" patch vendor-extract "$LARAVEL_FIXTURE_ROOT/vendor-artifact" "$LARAVEL_FIXTURE_ROOT/source.lock" --public-key "$public")"
# Artifact extraction is a separate private tree; no live application mutation.
mv "$verified" "$LARAVEL_FIXTURE_ROOT/verified-offline"
docker run --rm --network none -v "$LARAVEL_FIXTURE_ROOT/verified-offline:/app" -w /app "$LARAVEL_FIXTURE_IMAGE" sh -ec '
  mkdir -p app database/factories database/seeders
  COMPOSER_DISABLE_NETWORK=1 composer dump-autoload --no-scripts --no-plugins --no-interaction
  composer check-platform-reqs --no-dev
  php -r '"'"'require "vendor/autoload.php"; exit(\Fixture\Probe\Version::value() === "1.1.0" ? 0 : 1);'"'"'
'
echo 'PASS: signed Go vendor artifact extracted and actual Composer dependency loaded offline'
app php artisan migrate --force
# A dedicated route and migration, using the real framework and SQL driver.
app sh -c 'cat >> routes/web.php <<'"'"'PHP'"'"'
\Illuminate\Support\Facades\Route::get("/toolbox-fixture", fn() => response()->json(["records" => \Illuminate\Support\Facades\DB::table("toolbox_records")->count()]));
PHP
cat > database/migrations/2026_01_01_000000_create_toolbox_records.php <<'"'"'PHP'"'"'
<?php
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;
return new class extends Migration {
    public function up(): void { Schema::create("toolbox_records", function(Blueprint $table) { $table->id(); $table->string("payload"); }); }
    public function down(): void { Schema::dropIfExists("toolbox_records"); }
};
PHP'
app php artisan migrate --force
sql() { dc exec -T -e MYSQL_PWD=fixture-user-only db mariadb -ufixture_laravel fixture_laravel "$@"; }
sql -e "INSERT INTO toolbox_records (payload) VALUES ('before-update'),('preserve');"
dc up -d --no-deps php
status() { dc exec -T php curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8000/toolbox-fixture; }
for i in $(seq 1 30); do
  if [ "$(status || true)" = 200 ]; then break; fi
  sleep 1
done
test "$(status)" = 200
# Keep the PHP runtime alive while external requests are fenced.
dc exec -T php php artisan down --retry=60
test "$(status)" = 503
dc exec -T php sh -c 'cat > database/migrations/2026_01_02_000000_update_toolbox_records.php <<'"'"'PHP'"'"'
<?php
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;
return new class extends Migration {
    public function up(): void { Schema::table("toolbox_records", function(Blueprint $table) { $table->integer("migrated")->default(1); }); }
    public function down(): void { Schema::table("toolbox_records", function(Blueprint $table) { $table->dropColumn("migrated"); }); }
};
PHP'
dc exec -T php composer dump-autoload --no-interaction --no-scripts --no-plugins
dc exec -T php php artisan migrate --force
dc exec -T php php artisan config:clear
dc exec -T php php artisan view:clear
dc exec -T php php artisan config:cache
test "$(status)" = 503
test "$(sql -N -e 'SELECT COUNT(*) FROM toolbox_records WHERE migrated=1')" = 2
# An intentionally invalid migration must not open public traffic.
dc exec -T php sh -c 'cp database/migrations/2026_01_02_000000_update_toolbox_records.php database/migrations/2026_01_03_000000_invalid.php'
if dc exec -T php php artisan migrate --force; then
  echo 'expected migration failure' >&2; exit 1
fi
test "$(status)" = 503
dc exec -T php rm database/migrations/2026_01_03_000000_invalid.php
dc exec -T php php artisan migrate:status
dc exec -T php php artisan up
test "$(status)" = 200
dc exec -T php curl -fsS http://127.0.0.1:8000/toolbox-fixture | grep -q '"records":2'
echo 'PASS: actual Laravel maintenance, Composer autoload, MariaDB migration and HTTP readiness'
