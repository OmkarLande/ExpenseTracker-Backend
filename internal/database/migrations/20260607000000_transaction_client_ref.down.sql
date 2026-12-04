DROP INDEX IF EXISTS idx_transactions_user_client_ref;
ALTER TABLE transactions DROP COLUMN IF EXISTS client_ref;
