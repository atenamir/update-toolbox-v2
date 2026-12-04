# Real framework acceptance fixture

The original five-component staging matrix uses a deliberately small PHP
fixture. The additional Laravel job builds PHP 8.3 with Composer and runs
an actual Laravel 12 framework application against disposable MariaDB.
It verifies maintenance HTTP isolation, Composer autoload, actual Artisan
migrations (including failure), cache handling and readiness.

This is not Baadbaan or Technical Risk product acceptance. Framework
dependencies are resolved during the fixture build; the resolved versions
are local to that run. It does not establish offline vendor artifact
support, worker draining, supervisor or real customer deployment parity.
Keep the Composer fail-closed guard until the signed vendor format and
its source/target integrity verification are implemented.
