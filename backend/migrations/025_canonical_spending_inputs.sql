-- New canonical transactions retain all exact spending references and the
-- complete spend-redeemer index map; non-redeemer funding need not be retained.
-- NULL on earlier rows means unavailable evidence, not an empty input set.
-- Populate old rows only through the reviewed canonical history replay workflow.
ALTER TABLE chain_history_transactions
 ADD COLUMN spending_inputs jsonb
 CHECK (spending_inputs IS NULL OR jsonb_typeof(spending_inputs)='array'),
 ADD COLUMN spending_redeemers jsonb
 CHECK (spending_redeemers IS NULL OR jsonb_typeof(spending_redeemers)='object');
