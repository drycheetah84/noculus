-- Developer portal: who works on an app, its review, builds and channels.

-- review: '' (not sent) | pending | approved | rejected
ALTER TABLE apps ADD COLUMN review TEXT NOT NULL DEFAULT '';
ALTER TABLE apps ADD COLUMN review_note TEXT NOT NULL DEFAULT '';
UPDATE apps SET review='approved' WHERE published;

ALTER TABLE binaries ADD COLUMN notes TEXT NOT NULL DEFAULT '';
ALTER TABLE binaries ADD COLUMN uploaded_by TEXT NOT NULL DEFAULT '';

-- The release channel somebody gets the app from.
ALTER TABLE entitlements ADD COLUMN channel TEXT NOT NULL DEFAULT 'LIVE';

-- role: owner | admin | developer
CREATE TABLE app_team (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (app_id, user_id)
);
CREATE INDEX app_team_user_idx ON app_team(user_id);

-- Every channel but LIVE, whose build is apps.latest_binary_id.
CREATE TABLE release_channels (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    binary_id TEXT NOT NULL DEFAULT '',
    is_public BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (app_id, name)
);
-- state: invited | joined
CREATE TABLE channel_testers (
    app_id TEXT NOT NULL,
    channel TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (now()),
    PRIMARY KEY (app_id, channel, user_id),
    FOREIGN KEY (app_id, channel) REFERENCES release_channels(app_id, name) ON DELETE CASCADE
);
CREATE INDEX channel_testers_user_idx ON channel_testers(user_id);

INSERT INTO release_channels(app_id, name) SELECT a.id, c.value FROM apps a, json_each('["RC","BETA","ALPHA"]') c;
CREATE TRIGGER apps_channels AFTER INSERT ON apps BEGIN
    INSERT INTO release_channels(app_id, name) VALUES (NEW.id, 'RC'), (NEW.id, 'BETA'), (NEW.id, 'ALPHA');
END;
