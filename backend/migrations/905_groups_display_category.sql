SET LOCAL lock_timeout = '5s';

ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS display_category VARCHAR(32) NOT NULL DEFAULT '';
