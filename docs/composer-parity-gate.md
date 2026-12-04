# Composer parity safety gate (AUD-003)

V1 detects lockfile changes and includes affected vendor packages and their
metadata. Baadbaan also has special PhpExcel and Guzzle Promises inputs.

V2 retains the Git-only fail-closed guard, but now accepts an explicitly
prepared source dependency tree and a signed target vendor artifact. For
Baadbaan or Technical, the bundle builder verifies the artifact and checks
both composer.json and composer.lock against pinned Git commits. It emits
ordinary A/M/D entries and source/target dependency tree fingerprints.
The normal patch and recovery implementation verifies those fingerprints,
including rejecting unexpected vendor files. No live Composer install or
untrusted shell command is performed by the generator.

Use patch vendor-create with approved prepared release inputs, then supply
the absolute paths via bundle-create --vendor-source-baadbaan and
--vendor-baadbaan (or --vendor-source-technical and --vendor-technical).
Configure the trusted release public key, and sign the completed bundle.
The source dependency tree is trusted release-builder input; verify its
provenance independently. Protected path overlaps are rejected.

The Laravel fixture verifies real dependency upgrade and recovery in a
network-disabled PHP container via signed bundle generation and component
apply/recover. Product acceptance still requires the actual PHP image,
extensions, lockfiles, exact PhpExcel/Guzzle content, deployment ownership,
and compatibility with the production autoload and migration sequence.
The disposable fixture is not authorization for customer deployment.
