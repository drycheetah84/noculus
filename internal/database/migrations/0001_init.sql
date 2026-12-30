-- SQLite. now() and new_id() are functions of internal/database. Times are UTC
-- text of one fixed width, so that they compare and sort as text.

CREATE TABLE users (
    id TEXT PRIMARY KEY DEFAULT (new_id()),
    email TEXT NOT NULL UNIQUE,
    username TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL DEFAULT '',
    oculus_id TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    is_admin BOOLEAN NOT NULL DEFAULT FALSE,
    disabled BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TEXT NOT NULL DEFAULT (now())
);

CREATE TABLE sessions (
    token_hash BLOB PRIMARY KEY,
    user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    device_id TEXT,
    created_at TEXT NOT NULL DEFAULT (now()),
    expires_at TEXT NOT NULL,
    last_used_at TEXT,
    revoked_at TEXT,
    app_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user_idx ON sessions(user_id);
CREATE INDEX sessions_device_idx ON sessions(device_id);

CREATE TABLE feature_flags (
    name TEXT PRIMARY KEY,
    value TEXT NOT NULL DEFAULT '{}' CHECK (typeof(value)='text' AND json_valid(value)),
    updated_at TEXT NOT NULL DEFAULT (now())
);

CREATE TABLE apps (
    id TEXT PRIMARY KEY,
    package_name TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    developer_name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT 'Apps',
    icon_url TEXT NOT NULL DEFAULT '',
    hero_url TEXT NOT NULL DEFAULT '',
    version TEXT NOT NULL DEFAULT '',
    version_code INTEGER NOT NULL DEFAULT 1,
    latest_binary_id TEXT NOT NULL DEFAULT '',
    published BOOLEAN NOT NULL DEFAULT TRUE,
    metadata TEXT NOT NULL DEFAULT '{}' CHECK (typeof(metadata)='text' AND json_valid(metadata)),
    created_at TEXT NOT NULL DEFAULT (now()),
    updated_at TEXT NOT NULL DEFAULT (now())
);

CREATE TABLE binaries (
    id TEXT PRIMARY KEY,
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    package_name TEXT NOT NULL,
    version TEXT NOT NULL DEFAULT '',
    version_code INTEGER NOT NULL DEFAULT 1,
    size INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    blob_path TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (now())
);
CREATE INDEX binaries_app_idx ON binaries(app_id);

CREATE TABLE app_assets (
    id TEXT PRIMARY KEY DEFAULT (new_id()),
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    binary_id TEXT NOT NULL REFERENCES binaries(id) ON DELETE CASCADE,
    kind TEXT NOT NULL DEFAULT 'asset',
    filename TEXT NOT NULL,
    size INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    blob_path TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (now())
);

CREATE TABLE entitlements (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    source TEXT NOT NULL DEFAULT 'admin',
    active BOOLEAN NOT NULL DEFAULT TRUE,
    granted_at TEXT NOT NULL DEFAULT (now()),
    last_used_at TEXT,
    PRIMARY KEY (user_id, app_id)
);

CREATE TABLE cloud_backups (
    id TEXT PRIMARY KEY DEFAULT (new_id()),
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    app_id TEXT NOT NULL,
    size INTEGER NOT NULL DEFAULT 0,
    sha256 TEXT NOT NULL DEFAULT '',
    blob_path TEXT NOT NULL DEFAULT '',
    metadata TEXT NOT NULL DEFAULT '{}' CHECK (typeof(metadata)='text' AND json_valid(metadata)),
    created_at TEXT NOT NULL DEFAULT (now()),
    updated_at TEXT NOT NULL DEFAULT (now())
);
CREATE INDEX cloud_backups_user_idx ON cloud_backups(user_id);

CREATE TABLE devices (
    id TEXT PRIMARY KEY,
    user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    model TEXT NOT NULL DEFAULT 'eureka',
    serial TEXT NOT NULL DEFAULT '',
    soc_serial TEXT NOT NULL DEFAULT '',
    device_ent_id TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'active',
    metadata TEXT NOT NULL DEFAULT '{}' CHECK (typeof(metadata)='text' AND json_valid(metadata)),
    registered_at TEXT NOT NULL DEFAULT (now()),
    last_seen_at TEXT NOT NULL DEFAULT (now()),
    ota_channel TEXT NOT NULL DEFAULT 'stable'
);

CREATE TABLE device_certificates (
    id TEXT PRIMARY KEY DEFAULT (new_id()),
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    fingerprint_sha256 TEXT NOT NULL UNIQUE,
    subject TEXT NOT NULL,
    serial_hex TEXT NOT NULL,
    cert_pem TEXT NOT NULL,
    ca_fingerprint TEXT NOT NULL DEFAULT '',
    expires_at TEXT NOT NULL,
    revoked_at TEXT,
    created_at TEXT NOT NULL DEFAULT (now())
);
CREATE INDEX device_certificates_device_idx ON device_certificates(device_id);

CREATE TABLE device_challenges (
    challenge TEXT PRIMARY KEY,
    fingerprint_sha256 TEXT NOT NULL DEFAULT '',
    device_serial TEXT NOT NULL DEFAULT '',
    expires_at TEXT NOT NULL,
    used_at TEXT,
    created_at TEXT NOT NULL DEFAULT (now())
);

CREATE TABLE ota_channels (
    name TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT ''
);

CREATE TABLE ota_releases (
    id TEXT PRIMARY KEY DEFAULT (new_id()),
    channel TEXT NOT NULL REFERENCES ota_channels(name),
    version TEXT NOT NULL,
    build_fingerprint TEXT NOT NULL DEFAULT '',
    payload_path TEXT NOT NULL,
    payload_size INTEGER NOT NULL DEFAULT 0,
    payload_sha256 TEXT NOT NULL,
    properties_path TEXT NOT NULL DEFAULT '',
    rollback_index INTEGER NOT NULL DEFAULT 1,
    published BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TEXT NOT NULL DEFAULT (now()),
    device_type TEXT NOT NULL DEFAULT '',
    target_version INTEGER NOT NULL DEFAULT 0,
    base_version INTEGER NOT NULL DEFAULT 0,
    payload_offset INTEGER NOT NULL DEFAULT 0,
    payload_bytes INTEGER NOT NULL DEFAULT 0,
    payload_headers TEXT NOT NULL DEFAULT '[]' CHECK (typeof(payload_headers)='text' AND json_valid(payload_headers)),
    install_type TEXT NOT NULL DEFAULT '',
    file_checksum TEXT NOT NULL DEFAULT '',
    release_tag TEXT NOT NULL DEFAULT '',
    build_display_name TEXT NOT NULL DEFAULT '',
    semantic_version TEXT NOT NULL DEFAULT '',
    release_notes TEXT NOT NULL DEFAULT ''
);

CREATE TABLE telemetry_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source TEXT NOT NULL DEFAULT '',
    event_name TEXT NOT NULL DEFAULT '',
    payload TEXT NOT NULL DEFAULT '{}' CHECK (typeof(payload)='text' AND json_valid(payload)),
    received_at TEXT NOT NULL DEFAULT (now())
);

CREATE TABLE unknown_graphql_operations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    doc_id TEXT NOT NULL DEFAULT '',
    operation_name TEXT NOT NULL DEFAULT '',
    app_hint TEXT NOT NULL DEFAULT '',
    variables TEXT NOT NULL DEFAULT '{}' CHECK (typeof(variables)='text' AND json_valid(variables)),
    occurred_at TEXT NOT NULL DEFAULT (now())
);

CREATE TABLE audit_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    actor TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    subject TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT '{}' CHECK (typeof(detail)='text' AND json_valid(detail)),
    created_at TEXT NOT NULL DEFAULT (now())
);

CREATE INDEX ota_releases_channel_target_idx
    ON ota_releases(channel, target_version DESC) WHERE published;

INSERT INTO ota_channels(name, description) VALUES ('stable', 'Default release channel') ON CONFLICT DO NOTHING;

-- Social graph, presence, groups/calls, messaging and generic per-feature records.

-- One directed relation between two users.
-- kind: follow | follow_request | block | approved_contact | approved_request |
--       hide_suggestion | hide_met | met
CREATE TABLE social_edges (
    src TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    dst TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    seen BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (src, kind, dst),
    CHECK (src <> dst)
);
CREATE INDEX social_edges_dst_idx ON social_edges(dst, kind);

-- Per-user settings and small profile state (bio, privacy, nux flags, consent).
CREATE TABLE user_state (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    value TEXT NOT NULL CHECK (typeof(value)='text' AND json_valid(value)),
    updated_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (user_id, key)
);

CREATE TABLE social_groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    image_url TEXT NOT NULL DEFAULT '',
    is_public BOOLEAN NOT NULL DEFAULT FALSE,
    requires_approval BOOLEAN NOT NULL DEFAULT FALSE,
    is_direct BOOLEAN NOT NULL DEFAULT FALSE,
    creator TEXT REFERENCES users(id) ON DELETE SET NULL,
    app_id TEXT NOT NULL DEFAULT '',
    link_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL DEFAULT (now())
);

-- role: admin | member | pending | invited | banned
CREATE TABLE social_group_members (
    group_id TEXT NOT NULL REFERENCES social_groups(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL,
    invited_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    last_read INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX social_group_members_user_idx ON social_group_members(user_id);

CREATE TABLE social_messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    group_id TEXT NOT NULL REFERENCES social_groups(id) ON DELETE CASCADE,
    sender TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    body TEXT NOT NULL DEFAULT '',
    sticker_id TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (now())
);
CREATE INDEX social_messages_group_idx ON social_messages(group_id, id);

-- A party is a live call attached to a group.
CREATE TABLE parties (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES social_groups(id) ON DELETE CASCADE,
    leader TEXT REFERENCES users(id) ON DELETE SET NULL,
    join_policy TEXT NOT NULL DEFAULT 'INVITE_ONLY',
    max_size INTEGER NOT NULL DEFAULT 8,
    created_at TEXT NOT NULL DEFAULT (now())
);
CREATE INDEX parties_group_idx ON parties(group_id);

-- state: joined | invited
CREATE TABLE party_members (
    party_id TEXT NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    invited_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (party_id, user_id)
);
CREATE UNIQUE INDEX party_members_one_active ON party_members(user_id) WHERE state = 'joined';

CREATE TABLE presence (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    presence_id TEXT NOT NULL UNIQUE,
    app_id TEXT NOT NULL DEFAULT '',
    destination TEXT NOT NULL DEFAULT '',
    lobby_session TEXT NOT NULL DEFAULT '',
    match_session TEXT NOT NULL DEFAULT '',
    deeplink TEXT NOT NULL DEFAULT '',
    joinable BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TEXT NOT NULL DEFAULT (now())
);
CREATE INDEX presence_lobby_idx ON presence(lobby_session) WHERE lobby_session <> '';

-- Generic owned objects for features that only need create/read/update/list:
-- invites, remote launches, colocation peers, drive items, cast sessions,
-- push targets, abuse reports, feedback, surveys, ...
CREATE TABLE records (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
    subject TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    data TEXT NOT NULL DEFAULT '{}' CHECK (typeof(data)='text' AND json_valid(data)),
    created_at TEXT NOT NULL DEFAULT (now()),
    updated_at TEXT NOT NULL DEFAULT (now()),
    expires_at TEXT
);
CREATE INDEX records_user_idx ON records(kind, user_id, created_at DESC);
CREATE INDEX records_subject_idx ON records(kind, subject);

-- Accounts present on a headset (owner plus secondary/guest/test users).
CREATE TABLE device_users (
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_session_id TEXT NOT NULL DEFAULT '',
    added_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (device_id, user_id)
);

-- type: SIMPLE | COUNT | BITFIELD
CREATE TABLE sdk_achievements (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    api_name TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'SIMPLE',
    target INTEGER NOT NULL DEFAULT 0,
    bitfield_length INTEGER NOT NULL DEFAULT 0,
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    image_url TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (app_id, api_name)
);
CREATE TABLE sdk_achievement_progress (
    app_id TEXT NOT NULL,
    api_name TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    count INTEGER NOT NULL DEFAULT 0,
    bits TEXT NOT NULL DEFAULT '',
    unlocked_at TEXT,
    PRIMARY KEY (app_id, api_name, user_id),
    FOREIGN KEY (app_id, api_name) REFERENCES sdk_achievements(app_id, api_name) ON DELETE CASCADE
);

CREATE TABLE sdk_leaderboards (
    id TEXT PRIMARY KEY,
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    api_name TEXT NOT NULL,
    lower_is_better BOOLEAN NOT NULL DEFAULT FALSE,
    destination TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (now()),
    UNIQUE (app_id, api_name)
);
-- visibility: INVITE_ONLY | PUBLIC | PRIVATE
CREATE TABLE sdk_challenges (
    id TEXT PRIMARY KEY,
    leaderboard_id TEXT NOT NULL REFERENCES sdk_leaderboards(id) ON DELETE CASCADE,
    creator TEXT REFERENCES users(id) ON DELETE CASCADE,
    creation_type TEXT NOT NULL DEFAULT 'USER_CREATED',
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    visibility TEXT NOT NULL DEFAULT 'INVITE_ONLY',
    start_at TEXT NOT NULL DEFAULT (now()),
    end_at TEXT,
    created_at TEXT NOT NULL DEFAULT (now())
);
CREATE INDEX sdk_challenges_board_idx ON sdk_challenges(leaderboard_id);
-- state: joined | invited | declined
CREATE TABLE sdk_challenge_members (
    challenge_id TEXT NOT NULL REFERENCES sdk_challenges(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    updated_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (challenge_id, user_id)
);
-- board_id is a leaderboard or a challenge.
CREATE TABLE sdk_scores (
    id TEXT PRIMARY KEY,
    board_id TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    score INTEGER NOT NULL,
    metric INTEGER,
    extra_data TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT (now()),
    UNIQUE (board_id, user_id)
);
CREATE INDEX sdk_scores_order_idx ON sdk_scores(board_id, score);

-- type: CONSUMABLE | DURABLE | SUBSCRIPTION
CREATE TABLE sdk_products (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    sku TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'DURABLE',
    name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    icon_url TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (app_id, sku)
);
CREATE TABLE sdk_purchases (
    id TEXT PRIMARY KEY,
    app_id TEXT NOT NULL,
    sku TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    granted_at TEXT NOT NULL DEFAULT (now()),
    expires_at TEXT,
    consumed_at TEXT,
    FOREIGN KEY (app_id, sku) REFERENCES sdk_products(app_id, sku) ON DELETE CASCADE
);
CREATE INDEX sdk_purchases_user_idx ON sdk_purchases(user_id, app_id);
CREATE TABLE sdk_destinations (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    api_name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    deeplink_message TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (app_id, api_name)
);
