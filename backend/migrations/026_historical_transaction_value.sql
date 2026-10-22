-- Retain successful canonical transaction Value/action evidence for CNFT.
-- NULL on existing rows means unavailable, never an empty mint or interval.
-- Only reviewed canonical history replay may populate missing historical data;
-- current UTxOs, aggregate token supply and wall time cannot substitute.
ALTER TABLE chain_history_transactions
 ADD COLUMN transaction_mint jsonb
 CHECK (transaction_mint IS NULL OR jsonb_typeof(transaction_mint)='object'),
 ADD COLUMN minting_redeemers jsonb
 CHECK (minting_redeemers IS NULL OR jsonb_typeof(minting_redeemers)='object'),
 ADD COLUMN validity_interval jsonb
 CHECK (validity_interval IS NULL OR jsonb_typeof(validity_interval)='object');
