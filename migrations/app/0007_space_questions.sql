-- Questions the assistant asked a project's space in SpaceMan, or wants to ask
-- once a member of the space allows it. A row is stored before the question is
-- sent: its ID is the key that makes sending again safe.
--
-- The states have no CHECK: changing one would mean building the table again.
-- They are approval (waits for a member), asking, waiting (for the answer),
-- canceling and ended.
CREATE TABLE space_questions (
    id               TEXT PRIMARY KEY,
    -- One question for each request. No foreign key: the row outlives it.
    invocation_id    TEXT NOT NULL UNIQUE,
    conversation_id  TEXT REFERENCES conversations (id) ON DELETE SET NULL,
    space_id         TEXT NOT NULL,
    upstream_space   TEXT NOT NULL,
    asker            TEXT NOT NULL, -- account, else chat identity, for limits
    place            TEXT NOT NULL DEFAULT '', -- channel and topic; empty: private
    level            TEXT NOT NULL,
    effective_level  TEXT NOT NULL DEFAULT '',
    question         TEXT NOT NULL,
    context          TEXT NOT NULL DEFAULT '', -- only until the question arrived
    state            TEXT NOT NULL,
    outcome          TEXT NOT NULL DEFAULT '',
    inquiry_id       TEXT NOT NULL DEFAULT '',
    credential       TEXT NOT NULL DEFAULT '', -- fingerprint of the token that asked
    held_told        INTEGER NOT NULL DEFAULT 0 CHECK (held_told IN (0, 1)),
    message_seq      INTEGER REFERENCES conversation_messages (seq) ON DELETE SET NULL,
    -- The message on which a member allows the question, and who did.
    approval_message TEXT NOT NULL DEFAULT '',
    approver         TEXT NOT NULL DEFAULT '',
    attempts         INTEGER NOT NULL DEFAULT 0,
    next_attempt_at  INTEGER NOT NULL,
    last_error       TEXT NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL,
    asked_at         INTEGER, -- since when it counts towards the limits
    ended_at         INTEGER
) STRICT;
CREATE INDEX space_questions_due ON space_questions (next_attempt_at) WHERE state <> 'ended';
CREATE INDEX space_questions_conversation ON space_questions (conversation_id);
CREATE INDEX space_questions_asked ON space_questions (asked_at);
CREATE INDEX space_questions_message ON space_questions (message_seq);

-- Whatever deletes a conversation, also an account or a space, takes the text of
-- its questions with it. What was asked is then canceled in SpaceMan.
CREATE TRIGGER conversations_forget_questions BEFORE DELETE ON conversations BEGIN
    UPDATE space_questions SET question = '', context = '', next_attempt_at = 0,
        state = CASE WHEN state = 'ended' THEN state ELSE 'canceling' END WHERE conversation_id = OLD.id;
END;

-- The space a request was answered for. A direct message can change its space,
-- and what was said about one must not reach another. Of older requests nobody
-- knows it: '-' is no space, so a discussion does not go back beyond them.
ALTER TABLE invocations ADD COLUMN about_space TEXT NOT NULL DEFAULT '';
UPDATE invocations SET about_space = '-';
CREATE INDEX outgoing_messages_external ON outgoing_messages (external_id) WHERE external_id <> '';

-- The bell knew tasks only.
ALTER TABLE notifications ADD COLUMN conversation_id TEXT REFERENCES conversations (id) ON DELETE CASCADE;
CREATE INDEX notifications_conversation ON notifications (conversation_id) WHERE conversation_id IS NOT NULL;
