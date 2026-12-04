# Composer parity safety gate (AUD-003)

V1 Baadbaan/Technical generation detects composer.lock changes, runs Composer
install, generates a vendor-package difference and appends the affected vendor
content and installed metadata. V1 Baadbaan also appends PhpExcel and
Guzzle Promises as special cases. Those artifacts and their exact deployment
requirements must be established from the real release build input.

V2's Git-only archive format cannot prove that the correct vendor dependency
tree is available offline. Until a versioned signed dependency artifact and a
real Composer/Laravel acceptance fixture are implemented, the generator and
manifest verifier reject application-root composer.json/composer.lock changes.
This is an intentional fail-closed safety gate, not full V1 parity. Do not
remove the guard or mark AUD-003 resolved merely to make a release build pass.

Needed: source and target release trees, exact PHP image/extensions, Composer
lockfiles and the approved legacy vendor artifacts (including the PhpExcel
source and Guzzle version), with build/test credentials supplied via a trusted
secret store, not committed to the repository.
