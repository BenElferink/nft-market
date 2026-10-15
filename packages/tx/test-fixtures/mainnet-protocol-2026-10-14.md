This public protocol snapshot was read from `https://api.aggro.pro/chain/protocol`
on 2026-10-14. Protocol 11.0 was independently observed from
`https://api.koios.rest/api/v1/epoch_params?select=epoch_no,protocol_major,protocol_minor&order=epoch_no.desc&limit=1`
(epoch 661). The compiled-script integration test uses these exact V3 cost model
parameters with gOuroboros/Plutigo protocol 11 semantics.

The snapshot makes offline tests repeatable; it does not replace live protocol
queries. The test constructs and balances unsigned CBOR, evaluates every applied
Ask script against resolved synthetic inputs in a full ledger V3 context, and
checks the final body again. It covers ten different sellers, both one and ten
collection policies, base addresses, nonzero royalties, 32-byte asset names,
collateral, serialized size and per-redeemer/total budgets. It also passes the
body through independent Go validation and test-only wallet signatures/submission.
It never signs or submits to mainnet, and does not establish ledger settlement.

The suite reserves five percent of the captured memory limit and fifteen percent
of the CPU limit for these fixtures. A ten-item cap is an upper bound; actual
construction and evaluation must still reject a cart that exceeds current
protocol limits (for example, unusually large additional asset bundles).
