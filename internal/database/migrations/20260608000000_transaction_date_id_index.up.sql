CREATE INDEX IF NOT EXISTS idx_transactions_user_date_id_desc ON transactions(user_id, date DESC, id DESC);
