#!/usr/bin/env bash
# Disposable database fixture only; not a test of the Toolbox restore engine.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
project="toolbox-e2e-${RANDOM}-$$"
dc() { docker compose -p "$project" -f compose.yaml "$@"; }
work="$(mktemp -d)"
cleanup() {
  dc down --volumes --remove-orphans || true
  rm -rf -- "$work"
}
trap cleanup EXIT
dc up -d --wait --wait-timeout 180
sql() {
  dc exec -T -e MYSQL_PWD=lab-user-only db mariadb -utoolbox_lab toolbox_lab "$@"
}
sql <<'SQL'
CREATE TABLE records (id INT PRIMARY KEY, payload VARCHAR(100) NOT NULL);
INSERT INTO records VALUES (1,'before-update'),(2,'must-survive');
SQL
expected="$(sql --batch --skip-column-names -e 'SELECT * FROM records ORDER BY id')"
dc exec -T -e MYSQL_PWD=lab-user-only db mariadb-dump -utoolbox_lab --single-transaction --skip-lock-tables toolbox_lab > "$work/backup.sql"
test -s "$work/backup.sql"
sql -e "UPDATE records SET payload='after-update' WHERE id=1; DELETE FROM records WHERE id=2;"
# Intentional migration failure after a preceding mutation.
if sql -e 'ALTER TABLE records ADD COLUMN id INT'; then
  echo 'Expected migration failure' >&2
  exit 1
fi
sql < "$work/backup.sql"
actual="$(sql --batch --skip-column-names -e 'SELECT * FROM records ORDER BY id')"
test "$actual" = "$expected"
echo 'PASS: disposable MariaDB dump/import and migration failure fixture'
