# Compiled validator scope

Only Ask, Bid, and registry are in production scope and compiled into `plutus.json`. Crafted handler contexts live in `validator_context.test.ak` and do not add a validator to the blueprint.

The historical CIP-68 validator is archived at `../archive/cip68.ak`; no mint, burn, or CIP-68 metadata transaction builder is supported.

The holder-v1 source pins a dedicated fee authorization key in all three validators. Only its ledger required signature can waive the ordinary 2 ADA service floor. Ordinary and discounted positive service markers use the treasury enterprise address; a zero fee omits the marker. Crafted contexts exercise direct-spend attempts without that signer and confirm settlement obligations survive a waiver. Earlier frozen releases are rederived from `../archive/legacy-v1-plutus.json`; they retain their original parameters and behavior.
