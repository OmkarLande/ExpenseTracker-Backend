-- several schedules per user (e.g. monthly on the 1st and on the 11th)
ALTER TABLE report_schedules DROP CONSTRAINT IF EXISTS report_schedules_pkey;
ALTER TABLE report_schedules ADD COLUMN IF NOT EXISTS id BIGSERIAL PRIMARY KEY;
CREATE INDEX IF NOT EXISTS idx_report_schedules_user ON report_schedules (user_id);

-- remote config: change theme, email look or latest app version without shipping an app release
CREATE TABLE IF NOT EXISTS app_config (
    key TEXT PRIMARY KEY,
    value JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO app_config (key, value) VALUES
 ('theme', '{"accent":"#1F6F54","bg":"#F5F3EE","ink":"#14201B","income":"#2E8B57","expense":"#C0392B","onInkIncome":"#7FE0AE","onInkExpense":"#FF9B8E","onInkMuted":"#9FB8AA"}'),
 ('email_theme', '{"brand":"Finny","accent":"#1F6F54","ink":"#14201B","bg":"#F5F3EE","card":"#FFFFFF","income":"#2E8B57","expense":"#C0392B","muted":"#6B7A72","footer":"Sent by Finny. Manage email reports in Profile > Email Reports."}'),
 ('app_version', '{"latest":"1.18.1","min":"","store_url":"https://play.google.com/store/apps/details?id=com.ogom.FunckyExpenseTracker","message":"A new version of Finny is available."}')
ON CONFLICT (key) DO NOTHING;