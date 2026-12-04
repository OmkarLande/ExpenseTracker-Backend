-- idempotency key for transactions created from outside the app (e.g. a draft per bank SMS): the same key never creates two rows
ALTER TABLE transactions ADD COLUMN IF NOT EXISTS client_ref TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_transactions_user_client_ref ON transactions (user_id, client_ref) WHERE client_ref IS NOT NULL;
