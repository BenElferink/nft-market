CREATE INDEX CONCURRENTLY IF NOT EXISTS offers_best_amount ON offers (chain, policy_id, (amount_lovelace::numeric) DESC) WHERE amount_lovelace ~ '^[0-9]+$';
