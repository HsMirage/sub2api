-- The phone belongs to a console account. Clients cannot choose a different owner.
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS phone_accounts (
    user_id      BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    revision     BIGINT NOT NULL DEFAULT 0 CHECK (revision >= 0),
    used_bytes   BIGINT NOT NULL DEFAULT 0 CHECK (used_bytes >= 0),
    plan_gb      INT NOT NULL DEFAULT 1 CHECK (plan_gb IN (1, 5, 10, 100)),
    paid_until   TIMESTAMPTZ,
    plan_version BIGINT NOT NULL DEFAULT 0,
    group_id     BIGINT REFERENCES groups(id) ON DELETE SET NULL,
    model        VARCHAR(200) NOT NULL DEFAULT '',
    temperature  NUMERIC(3,2) NOT NULL DEFAULT 0.7 CHECK (temperature BETWEEN 0 AND 2),
    image_group_id BIGINT REFERENCES groups(id) ON DELETE SET NULL,
    image_model VARCHAR(200) NOT NULL DEFAULT '',
    image_mode VARCHAR(7) NOT NULL DEFAULT 'off' CHECK (image_mode IN ('off', 'request', 'auto')),
    image_daily_limit INT NOT NULL DEFAULT 3 CHECK (image_daily_limit BETWEEN 1 AND 100)
);

-- Keep only a receipt for submitted calls. A retry remains a duplicate even
-- after midnight. Never store prompts, generated images or credentials here.
CREATE TABLE IF NOT EXISTS phone_image_requests (
    user_id    BIGINT NOT NULL REFERENCES phone_accounts(user_id) ON DELETE CASCADE,
    request_id UUID NOT NULL,
    used_on    DATE NOT NULL,
    PRIMARY KEY (user_id, request_id)
);
CREATE INDEX IF NOT EXISTS phone_image_requests_daily ON phone_image_requests(user_id, used_on);

-- Stable, opaque SHA-256 record identifiers. No chat text in paths or logs.
CREATE TABLE IF NOT EXISTS phone_records (
    user_id   BIGINT NOT NULL REFERENCES phone_accounts(user_id) ON DELETE CASCADE,
    name      CHAR(64) NOT NULL,
    revision  BIGINT NOT NULL,
    -- NULL retains the deletion revision without keeping content.
    payload   BYTEA CHECK (octet_length(payload) BETWEEN 1 AND 4194304),
    PRIMARY KEY (user_id, name),
    UNIQUE (user_id, revision)
);

CREATE TABLE IF NOT EXISTS phone_group_keys (
    user_id    BIGINT NOT NULL REFERENCES phone_accounts(user_id) ON DELETE CASCADE,
    group_id   BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    api_key_id BIGINT NOT NULL UNIQUE REFERENCES api_keys(id) ON DELETE CASCADE,
    sealed     TEXT NOT NULL,
    PRIMARY KEY (user_id, group_id)
);

CREATE TABLE IF NOT EXISTS phone_storage_orders (
    user_id      BIGINT NOT NULL REFERENCES phone_accounts(user_id) ON DELETE CASCADE,
    order_id     UUID NOT NULL,
    plan_gb      INT NOT NULL CHECK (plan_gb IN (5, 10, 100)),
    amount_cents INT NOT NULL CHECK (amount_cents > 0),
    paid_until   TIMESTAMPTZ NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, order_id)
);
