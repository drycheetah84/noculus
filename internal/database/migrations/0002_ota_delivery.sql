-- OTA delivery (OSUpdater /firmware_ota_update): per-release addressing of the
-- update_engine payload inside the stored file, numeric versions for
-- incremental matching, and per-device release channels.
ALTER TABLE ota_releases
    ADD COLUMN IF NOT EXISTS device_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS target_version BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS base_version BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS payload_offset BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS payload_bytes BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS payload_headers JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS install_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS file_checksum TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS release_tag TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS build_display_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS semantic_version TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS release_notes TEXT NOT NULL DEFAULT '';

-- Releases created before this migration carried the version only as text.
UPDATE ota_releases SET target_version = version::bigint
    WHERE target_version = 0 AND version ~ '^[0-9]{1,18}$';
UPDATE ota_releases SET payload_bytes = payload_size WHERE payload_bytes = 0;

CREATE INDEX IF NOT EXISTS ota_releases_channel_target_idx
    ON ota_releases(channel, target_version DESC) WHERE published;

ALTER TABLE devices ADD COLUMN IF NOT EXISTS ota_channel TEXT NOT NULL DEFAULT 'stable';
