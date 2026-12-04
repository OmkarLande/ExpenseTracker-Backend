-- emoji as an icon (also shown in report emails), and soft delete: a removed category keeps a row here so old transactions still resolve its name
ALTER TABLE categories ADD COLUMN IF NOT EXISTS emoji TEXT;
ALTER TABLE user_category_overrides ADD COLUMN IF NOT EXISTS emoji TEXT;
ALTER TABLE user_category_overrides ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
UPDATE user_category_overrides SET deleted_at = NOW() WHERE hidden AND deleted_at IS NULL;
ALTER TABLE user_category_overrides DROP COLUMN IF EXISTS hidden;
