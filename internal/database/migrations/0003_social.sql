-- Social graph, presence, groups/calls, messaging and generic per-feature records.

-- One directed relation between two users.
-- kind: follow | follow_request | block | approved_contact | approved_request |
--       hide_suggestion | hide_met | met
CREATE TABLE IF NOT EXISTS social_edges (
    src UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    dst UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    seen BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (src, kind, dst),
    CHECK (src <> dst)
);
CREATE INDEX IF NOT EXISTS social_edges_dst_idx ON social_edges(dst, kind);

-- Per-user settings and small profile state (bio, privacy, nux flags, consent).
CREATE TABLE IF NOT EXISTS user_state (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    value JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key)
);

CREATE TABLE IF NOT EXISTS social_groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    image_url TEXT NOT NULL DEFAULT '',
    is_public BOOLEAN NOT NULL DEFAULT FALSE,
    requires_approval BOOLEAN NOT NULL DEFAULT FALSE,
    is_direct BOOLEAN NOT NULL DEFAULT FALSE,
    creator UUID REFERENCES users(id) ON DELETE SET NULL,
    app_id TEXT NOT NULL DEFAULT '',
    link_hash TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- role: admin | member | pending | invited | banned
CREATE TABLE IF NOT EXISTS social_group_members (
    group_id TEXT NOT NULL REFERENCES social_groups(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL,
    invited_by UUID REFERENCES users(id) ON DELETE SET NULL,
    last_read BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);
CREATE INDEX IF NOT EXISTS social_group_members_user_idx ON social_group_members(user_id);

CREATE TABLE IF NOT EXISTS social_messages (
    id BIGSERIAL PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES social_groups(id) ON DELETE CASCADE,
    sender UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    body TEXT NOT NULL DEFAULT '',
    sticker_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS social_messages_group_idx ON social_messages(group_id, id);

-- A party is a live call attached to a group.
CREATE TABLE IF NOT EXISTS parties (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES social_groups(id) ON DELETE CASCADE,
    leader UUID REFERENCES users(id) ON DELETE SET NULL,
    join_policy TEXT NOT NULL DEFAULT 'INVITE_ONLY',
    max_size INT NOT NULL DEFAULT 8,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS parties_group_idx ON parties(group_id);

-- state: joined | invited
CREATE TABLE IF NOT EXISTS party_members (
    party_id TEXT NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    invited_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (party_id, user_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS party_members_one_active ON party_members(user_id) WHERE state = 'joined';

CREATE TABLE IF NOT EXISTS presence (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    presence_id TEXT NOT NULL UNIQUE,
    app_id TEXT NOT NULL DEFAULT '',
    destination TEXT NOT NULL DEFAULT '',
    lobby_session TEXT NOT NULL DEFAULT '',
    match_session TEXT NOT NULL DEFAULT '',
    deeplink TEXT NOT NULL DEFAULT '',
    joinable BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS presence_lobby_idx ON presence(lobby_session) WHERE lobby_session <> '';

-- Generic owned objects for features that only need create/read/update/list:
-- invites, remote launches, colocation peers, drive items, cast sessions,
-- push targets, abuse reports, feedback, surveys, ...
CREATE TABLE IF NOT EXISTS records (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    user_id UUID REFERENCES users(id) ON DELETE CASCADE,
    subject TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    data JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS records_user_idx ON records(kind, user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS records_subject_idx ON records(kind, subject);

-- Accounts present on a headset (owner plus secondary/guest/test users).
CREATE TABLE IF NOT EXISTS device_users (
    device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_session_id TEXT NOT NULL DEFAULT '',
    added_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (device_id, user_id)
);
