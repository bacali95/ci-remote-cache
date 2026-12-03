ALTER TABLE app_settings
    DROP COLUMN IF EXISTS auto_prune_max_age_seconds,
    DROP COLUMN IF EXISTS auto_prune_unread_after_seconds,
    DROP COLUMN IF EXISTS auto_prune_interval_seconds;
