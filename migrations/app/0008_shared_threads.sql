-- A thread of a channel that more than one person has written in needs a mention
-- from everybody, for good: also when what the others wrote is deleted since.
ALTER TABLE conversations ADD COLUMN shared INTEGER NOT NULL DEFAULT 0 CHECK (shared IN (0, 1));

-- Every message in a thread looks for its conversation, in Discord without the
-- channel.
CREATE INDEX conversations_thread ON conversations (platform, installation, thread_id);
