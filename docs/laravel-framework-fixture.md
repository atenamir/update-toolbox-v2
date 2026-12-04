# Framework and recovery acceptance boundaries

The original five-component staging matrix uses a deliberately small PHP
fixture. The additional Laravel job builds PHP 8.3 with Composer and runs
an actual Laravel 12 framework application against disposable MariaDB.
It verifies maintenance HTTP isolation, Composer autoload, actual Artisan
migrations (including failure), cache handling and readiness.

## Offline dependency artifact

The fixture builds a real local Composer package upgrade, signs the prepared
vendor tree with the Go vendor artifact command, verifies and extracts it
against the source lockfile, and checks the new dependency and platform
requirements inside a container with networking disabled. The fixture also folds the authenticated vendor changes into a signed
multi-component bundle and exercises component apply/recover offline,
checking both the upgraded and restored package versions. The Git-only
Composer guard remains enabled; full product execution acceptance is still
required. Never treat a prepared
vendor directory as trusted solely because its installed package metadata
matches composer.lock; the build environment and signing key must be trusted.

## Recovery

Durable service snapshots bind SQL and storage content to the operation,
service, source version and database. Publication requires a completion
marker and synchronized file/directory contents. Recovery verifies the
approved SQL bytes in a private copy before invoking MariaDB. This primitive
does not by itself fence application writers, reconcile every database object,
or prove the identity of a production database server. Use a private trusted
backup directory, separate from temporary dump storage, and do not expose
backup credentials in logs or command arguments.

The Linux patch fixture also verifies ownership round trips and file/directory
transitions. New-file ownership policy and extended filesystem metadata
remain deployment concerns. The staging journal verifies operation identity
and recovery-plan checksums, and holds a kernel lock; a real host reboot and
disk failure acceptance test are still required.

## Acceptance boundary

These are real framework and database tests, not Baadbaan or Technical Risk
product acceptance. Framework dependencies are resolved during fixture build.
Product inventory, actual supervisor/worker/scheduler coordination, special
legacy vendor packages, product-specific dependency rollback, and real deployment
parity must be established before removing the staging-only guard.
