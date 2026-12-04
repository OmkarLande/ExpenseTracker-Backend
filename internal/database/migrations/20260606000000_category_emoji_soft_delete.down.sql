ALTER TABLE user_category_overrides ADD COLUMN IF NOT EXISTS hidden BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE user_category_overrides SET hidden = TRUE WHERE deleted_at IS NOT NULL;
ALTER TABLE user_category_overrides DROP COLUMN IF EXISTS deleted_at;
ALTER TABLE user_category_overrides DROP COLUMN IF EXISTS emoji;
ALTER TABLE categories DROP COLUMN IF EXISTS emoji;
