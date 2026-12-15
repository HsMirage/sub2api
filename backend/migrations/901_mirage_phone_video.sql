-- Video generation preferences for Mirage Space (phone_accounts).
SET LOCAL lock_timeout = '5s';

ALTER TABLE phone_accounts
    ADD COLUMN IF NOT EXISTS video_group_id BIGINT REFERENCES groups(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS video_model VARCHAR(200) NOT NULL DEFAULT '';
