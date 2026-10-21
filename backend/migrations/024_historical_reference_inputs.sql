-- Preserve exact reference identities and ledger order for historical settlement.
-- NULL ordinals/reference inputs on existing rows mean evidence is unavailable;
-- only a canonical history replay can establish it. Never backfill from live UTxOs.
ALTER TABLE chain_history_transactions
 ADD COLUMN reference_inputs jsonb CHECK (reference_inputs IS NULL OR jsonb_typeof(reference_inputs)='array'),
 ADD COLUMN transaction_index integer CHECK (transaction_index>=0),
 ADD COLUMN spends_inputs boolean NOT NULL DEFAULT false;
ALTER TABLE chain_history_outputs
 ADD COLUMN created_tx_index integer CHECK (created_tx_index>=0),
 ADD COLUMN spent_tx_index integer CHECK (spent_tx_index>=0);
