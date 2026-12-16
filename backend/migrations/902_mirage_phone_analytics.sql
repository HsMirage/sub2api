-- Analytics timestamps for Mirage Space (phone_accounts).
-- Backward compatible with older application versions (defaults populate automatically).
SET LOCAL lock_timeout = '5s';

ALTER TABLE phone_accounts
    ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

-- Best-effort historical backfill from existing bound keys, storage orders, and usage logs.
UPDATE phone_accounts pa
SET created_at = LEAST(
        pa.created_at,
        COALESCE(
            (SELECT MIN(k.created_at)
             FROM phone_group_keys pgk
             JOIN api_keys k ON k.id = pgk.api_key_id
             WHERE pgk.user_id = pa.user_id),
            pa.created_at
        ),
        COALESCE(
            (SELECT MIN(o.created_at)
             FROM phone_storage_orders o
             WHERE o.user_id = pa.user_id),
            pa.created_at
        )
    ),
    last_seen_at = GREATEST(
        pa.last_seen_at,
        COALESCE(
            (SELECT MAX(l.created_at)
             FROM phone_group_keys pgk
             JOIN usage_logs l ON l.api_key_id = pgk.api_key_id
             WHERE pgk.user_id = pa.user_id),
            pa.last_seen_at
        )
    );

CREATE INDEX IF NOT EXISTS idx_phone_accounts_created_at ON phone_accounts(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_phone_accounts_last_seen_at ON phone_accounts(last_seen_at DESC);
