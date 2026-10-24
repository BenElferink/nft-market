# Native history fixtures

The six original public mainnet blocks in this directory are copied unchanged
from `github.com/blinklabs-io/gouroboros v0.210.0/internal/testdata` under its
Apache-2.0 license. The license is retained at
`../../../evidence/testdata/LICENSE.gouroboros`. The original Conway fixture is
shared from `../../../evidence/testdata/conway_block.hex`, whose byte identity is
also frozen by the PR51 evidence contract.

These are offline decoder and projection fixtures. They do not qualify a live
provider, production stream format, billed stream coefficients or recovery on a
deployment target. The constructed PR51 fixture in `history_native_test.go`
covers noncanonical datums, large Values, mint/burn, signer/reference sets,
redeemer pointers, metadata and phase-2 failure without claiming that its
constructed block occurred on mainnet.
