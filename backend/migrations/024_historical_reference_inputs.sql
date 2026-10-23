-- Preserve exact references, body required-signers and historical ledger order.
-- NULL ordinals/references/body signers on existing rows mean proof is unavailable;
-- only a canonical history replay can establish it. Never backfill from live UTxOs.
ALTER TABLE chain_history_transactions
 ADD COLUMN reference_inputs jsonb CHECK (reference_inputs IS NULL OR jsonb_typeof(reference_inputs)='array'),
 ADD COLUMN transaction_index integer CHECK (transaction_index>=0),
 ADD COLUMN spends_inputs boolean NOT NULL DEFAULT false,
 ADD COLUMN required_extra_signatories jsonb CHECK (required_extra_signatories IS NULL OR jsonb_typeof(required_extra_signatories)='array');
ALTER TABLE chain_history_outputs
 ADD COLUMN created_tx_index integer CHECK (created_tx_index>=0),
 ADD COLUMN spent_tx_index integer CHECK (spent_tx_index>=0);
