# Compiled validator scope

Only Ask, Bid, and registry are in production scope and compiled into `plutus.json`. Crafted handler contexts live in `validator_context.test.ak` and do not add a validator to the blueprint.

The historical CIP-68 validator is archived at `../archive/cip68.ak`; no mint, burn, or CIP-68 metadata transaction builder is supported.
