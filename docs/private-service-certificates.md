# Offline private service certificates

The private broker and fee authorizer authenticate a dedicated CA and one exact
URI SAN: `spiffe://aggro.internal/api`, `/broker`, `/authorizer`, or `/console`.
TLS clients also verify the exact server DNS name. A valid certificate does not
replace each handler's allowed-role check.

The operator-only `cmd/servicecert` helper generates local Ed25519 material using
Go's cryptographic random source. It makes no network requests and is excluded
from the runtime image. Create the offline CA once, outside the repository:

```sh
go -C backend run ./cmd/servicecert ca --out-dir /secure/offline/aggro-ca
```

Create a new output directory for each service. Supply the actual private Render
DNS name used in `BROKER_ORIGIN` or `FEE_AUTHORIZER_URL`; do not use these example
names in deployment:

```sh
go -C backend run ./cmd/servicecert leaf \
  --ca-dir /secure/offline/aggro-ca \
  --out-dir /secure/provisioning/authorizer-2026-10 \
  --role authorizer --dns actual-authorizer-private-host --days 30
```

Repeat with `--role api`, `broker`, and `console` as needed and each service's
exact DNS names. `--dns` accepts up to eight comma-separated lowercase DNS names;
wildcards, IP addresses, paths and duplicates are rejected. Leaves have both
server and client authentication usages and at most 30 days of validity. The CA
has at most 365 days of validity, cannot issue another CA, and must cover the
entire requested leaf lifetime.

Every output directory must be new and absolute. The helper creates it with mode
0700 and each file with mode 0600, refuses overwrite, and prints no key material.
CA output is `ca.crt` and `ca.key`; leaf output is `ca.crt`, `service.crt` and
`service.key`. Keep `ca.key` offline. Only a service's own leaf key/certificate and
CA certificate belong in its Render secret files, bound by `SERVICE_KEY_FILE`,
`SERVICE_CERT_FILE`, and `SERVICE_CA_FILE`. Never place the CA private key in a
service, image, repository, issue, log or shared environment group.

Renew into new directories before expiry. The runtime loads credentials at startup,
so leaf rotation requires a coordinated restart using the new secret files.
For CA rotation, distribute a reviewed overlap trust bundle and new leaves before
removing the old CA; the helper does not automate deployment or trust rollout.
Native provisioning still requires exact Render hostnames, private listeners,
secret-file installation and real allowed/denied handshake checks. Local tests
use synthetic files and loopback mTLS; they do not establish deployed identity.
