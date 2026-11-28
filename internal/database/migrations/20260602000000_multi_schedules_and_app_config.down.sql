DROP TABLE IF EXISTS app_config;
DROP INDEX IF EXISTS idx_report_schedules_user;
ALTER TABLE report_schedules DROP COLUMN IF EXISTS id;