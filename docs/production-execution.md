# Production execution admission

`update-toolbox update BUNDLE --ack-production --config CONFIG` and
`POST /v1/update` use the shared update engine only when
`production_execution` is explicitly enabled. Production and staging modes are
mutually exclusive.

Production admission is fail-closed and requires all of the following before a
bundle is parsed:

- a trusted Ed25519 bundle public key and mandatory bundle signatures;
- deployment checks and public health probes for every affected component;
- native SQL/storage backup with a persistent backup directory;
- persistent state and approved bundle inventory directories; and
- the existing operation lock, journal, writer fences and exact recovery plan.

`TOOLBOX_PRODUCTION_EXECUTION` and `TOOLBOX_NATIVE_SERVICE_BACKUP` are the
environment equivalents. The old staging flags remain isolated compatibility
settings and cannot be enabled together with production mode.

This admission boundary does not by itself certify a customer deployment. The
configured service hooks, file deployment, Toolbox supervised activation,
database schema coverage, crash/reboot recovery and real Baadbaan acceptance
must still pass on the recoverable test machine before production approval.
