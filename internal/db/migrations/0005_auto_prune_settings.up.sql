-- Auto-prune (janitor) thresholds, previously hard-coded in cmd/server.
-- Defaults match those old constants: delete anything older than 30 days,
-- or older than 14 days and unread for 14 days, sweeping every 6 hours.
ALTER TABLE app_settings
    ADD COLUMN auto_prune_max_age_seconds      BIGINT NOT NULL DEFAULT 2592000,
    ADD COLUMN auto_prune_unread_after_seconds BIGINT NOT NULL DEFAULT 1209600,
    ADD COLUMN auto_prune_interval_seconds     BIGINT NOT NULL DEFAULT 21600;
