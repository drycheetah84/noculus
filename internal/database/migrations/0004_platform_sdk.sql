-- App tokens carry the application they were issued to; the Platform SDK
-- resolves "application/..." paths from it.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS app_id TEXT NOT NULL DEFAULT '';

-- type: SIMPLE | COUNT | BITFIELD
CREATE TABLE IF NOT EXISTS sdk_achievements (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    api_name TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'SIMPLE',
    target BIGINT NOT NULL DEFAULT 0,
    bitfield_length INT NOT NULL DEFAULT 0,
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    image_url TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, api_name)
);
CREATE TABLE IF NOT EXISTS sdk_achievement_progress (
    app_id TEXT NOT NULL,
    api_name TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    count BIGINT NOT NULL DEFAULT 0,
    bits TEXT NOT NULL DEFAULT '',
    unlocked_at TIMESTAMPTZ,
    PRIMARY KEY (app_id, api_name, user_id),
    FOREIGN KEY (app_id, api_name) REFERENCES sdk_achievements(app_id, api_name) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS sdk_leaderboards (
    id TEXT PRIMARY KEY,
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    api_name TEXT NOT NULL,
    lower_is_better BOOLEAN NOT NULL DEFAULT FALSE,
    destination TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (app_id, api_name)
);
-- visibility: INVITE_ONLY | PUBLIC | PRIVATE
CREATE TABLE IF NOT EXISTS sdk_challenges (
    id TEXT PRIMARY KEY,
    leaderboard_id TEXT NOT NULL REFERENCES sdk_leaderboards(id) ON DELETE CASCADE,
    creator UUID REFERENCES users(id) ON DELETE CASCADE,
    creation_type TEXT NOT NULL DEFAULT 'USER_CREATED',
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    visibility TEXT NOT NULL DEFAULT 'INVITE_ONLY',
    start_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    end_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS sdk_challenges_board_idx ON sdk_challenges(leaderboard_id);
-- state: joined | invited | declined
CREATE TABLE IF NOT EXISTS sdk_challenge_members (
    challenge_id TEXT NOT NULL REFERENCES sdk_challenges(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (challenge_id, user_id)
);
-- board_id is a leaderboard or a challenge.
CREATE TABLE IF NOT EXISTS sdk_scores (
    id TEXT PRIMARY KEY,
    board_id TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    score BIGINT NOT NULL,
    metric BIGINT,
    extra_data TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (board_id, user_id)
);
CREATE INDEX IF NOT EXISTS sdk_scores_order_idx ON sdk_scores(board_id, score);

-- type: CONSUMABLE | DURABLE | SUBSCRIPTION
CREATE TABLE IF NOT EXISTS sdk_products (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    sku TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'DURABLE',
    name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    icon_url TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (app_id, sku)
);
CREATE TABLE IF NOT EXISTS sdk_purchases (
    id TEXT PRIMARY KEY,
    app_id TEXT NOT NULL,
    sku TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    granted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ,
    consumed_at TIMESTAMPTZ,
    FOREIGN KEY (app_id, sku) REFERENCES sdk_products(app_id, sku) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS sdk_purchases_user_idx ON sdk_purchases(user_id, app_id);
CREATE TABLE IF NOT EXISTS sdk_destinations (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    api_name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    deeplink_message TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (app_id, api_name)
);
