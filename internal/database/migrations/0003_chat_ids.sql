-- The headset repeats a message until it hears that it arrived. The id that it
-- gave the message tells a repetition from a new one.
ALTER TABLE social_messages ADD COLUMN client_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX social_messages_client_idx ON social_messages(sender, client_id) WHERE client_id<>'';
