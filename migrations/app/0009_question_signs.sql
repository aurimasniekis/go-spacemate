-- The message of whoever asked shows that a question waits. Where that message
-- is, and whether the sign is on it, survive a restart and the deletion of the
-- conversation. The first is empty where there is no such message. signed is 0
-- without the sign, 1 where the platform may or may not have it, and 2 with it.
ALTER TABLE space_questions ADD COLUMN sign_message TEXT NOT NULL DEFAULT '';
ALTER TABLE space_questions ADD COLUMN signed INTEGER NOT NULL DEFAULT 0 CHECK (signed IN (0, 1, 2));
