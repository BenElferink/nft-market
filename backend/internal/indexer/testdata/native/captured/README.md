# Captured post-action cursor fixtures

These public Cardano mainnet blocks were captured on 2026-11-07 by the isolated
Adder bridge using one bounded FollowTip Apply per sample, after an independent
exact-point Ogmios proof. Each file is the original node-to-client CBOR wrapper;
the regression validates its SHA-256, raw bytes, header/body identity and decoded
transactions. No credential, provider error, wallet secret or fabricated block
is included.

| File | Height / slot | Wrapped SHA-256 | Sanitized capture receipt SHA-256 |
| --- | --- | --- | --- |
| `mary-apply.cbor` | 5406747 / 23068800 | `ef369bf1e9bc571e8ce9a1507a792d20da49fc2a09ca0c6bd9ce18e1e01dbc14` | `16643a06638c2e9fca3a87601aaaef6afcf6c7749b11be616333b7f72bd82d2f` |
| `oct31-apply.cbor` | 14140516 / 201899069 | `e9d28b7d2487930bd90939c6bf317ad33deaea731904b82099165186bb2f268a` | `b25377ebf793de868bcba504c529e3089f594d17135188128f070a94c69e4ca1` |

The capture bridge binary SHA-256 was
`60fd1424c2197507710b65f7c9ce8acd87823c5c6df9054909b68968a0a8242f`.
Each actual post-action tip equaled the corresponding applied block's exact
slot/hash. The regression preserves that observation. Its independent
confirmation-head peer is synthetic and supplies no native stability, metering,
remote-retirement, full-history or activation proof. See
[the source contract](../../../../../../docs/adder-source.md).
