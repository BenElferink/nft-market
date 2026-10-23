-- The actual successful canonical ledger fee is distinct from input/output
-- difference, which may include deposits or withdrawals. Old rows stay unknown.
ALTER TABLE chain_history_transactions ADD COLUMN transaction_fee text
 CHECK (transaction_fee IS NULL OR (transaction_fee ~ '^(0|[1-9][0-9]{0,19})$' AND transaction_fee::numeric<=18446744073709551615));
