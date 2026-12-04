# Signed release bundles

Generate the release signing key on a trusted build machine, never on a customer host:

```sh
update-toolbox patch signing-key-create /secure/release.seed
update-toolbox patch bundle-sign release.tar.gz --key /secure/release.seed
```

Record the printed public key in the operator-owned JSON configuration:

```json
{
  "require_bundle_signature": true,
  "bundle_public_key": "<64 hex characters printed by signing-key-create>"
}
```

Merge these fields into the existing complete deployment configuration. Distribute
the public key through an independent trusted channel. Distribute both the bundle
and its detached binary `.sig` file; never distribute the signing seed. On Unix,
the seed must be accessible only to its owner. On Windows, secure the seed using
filesystem ACLs. Signing never overwrites an existing key or signature file.

Use `patch bundle-signature-verify` for stand-alone verification or
`patch bundle-preflight --config ...` with the usual installed-version flags.
Configured API preflight, workflow planning and staging execution enforce the
same pinned public key. If the required-signature option is enabled, missing
key material is a configuration error; missing or invalid signatures reject
the artifact. Unsigned compatibility remains available for explicitly untrusted
laboratory fixtures with no configured key. Do not use that mode for customer
deployment.

This verifies release authenticity and integrity, not the safety of the signed
application code. Normal version, target, backup, journal and recovery checks
remain mandatory. Key rotation is a coordinated operator change to the trusted
configuration; never accept keys from the bundle or HTTP request.
