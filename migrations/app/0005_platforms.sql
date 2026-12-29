-- +sqlmigrate NO TRANSACTION
--
-- A list of platforms in a CHECK can only change with a new table. These four
-- lose theirs: the program knows which platforms there are.
--
-- Dropping a table deletes the rows of others through ON DELETE CASCADE, unless
-- foreign keys are off, and they cannot be turned off within a transaction. So
-- this file has its own. It can run twice: the second time copies the same rows.
PRAGMA foreign_keys = OFF;
BEGIN IMMEDIATE;

CREATE TABLE external_identities_new (
    id           TEXT PRIMARY KEY,
    platform     TEXT NOT NULL,
    installation TEXT NOT NULL,
    external_id  TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    is_bot       INTEGER NOT NULL DEFAULT 0 CHECK (is_bot IN (0, 1)),
    is_foreign   INTEGER NOT NULL DEFAULT 0 CHECK (is_foreign IN (0, 1)),
    user_id      TEXT REFERENCES users (id) ON DELETE SET NULL,
    linked_at    INTEGER,
    active_space TEXT REFERENCES spaces (id) ON DELETE SET NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    -- Somebody separated this identity from its account. Its address does not link
    -- it again; a code does.
    separated    INTEGER NOT NULL DEFAULT 0 CHECK (separated IN (0, 1)),
    UNIQUE (platform, installation, external_id)
) STRICT;
INSERT INTO external_identities_new (
    id, platform, installation, external_id, display_name, is_bot, is_foreign, user_id, linked_at, active_space, created_at, updated_at,
    separated)
SELECT
    id, platform, installation, external_id, display_name, is_bot, is_foreign, user_id, linked_at, active_space, created_at, updated_at,
    separated
FROM external_identities;
DROP TABLE external_identities;
ALTER TABLE external_identities_new RENAME TO external_identities;
CREATE INDEX external_identities_user ON external_identities (user_id);

CREATE TABLE chat_bindings_new (
    id              TEXT PRIMARY KEY,
    platform        TEXT NOT NULL,
    installation    TEXT NOT NULL,
    channel_id      TEXT NOT NULL,
    topic_id        TEXT NOT NULL DEFAULT '',
    name            TEXT NOT NULL DEFAULT '',
    space_id        TEXT REFERENCES spaces (id) ON DELETE SET NULL,
    enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    reply_triggers  INTEGER NOT NULL DEFAULT 0 CHECK (reply_triggers IN (0, 1)),
    allow_proposals INTEGER NOT NULL DEFAULT 1 CHECK (allow_proposals IN (0, 1)),
    allow_foreign   INTEGER NOT NULL DEFAULT 0 CHECK (allow_foreign IN (0, 1)),
    inquiry_access  TEXT NOT NULL DEFAULT 'board_only',
    notify          INTEGER NOT NULL DEFAULT 1 CHECK (notify IN (0, 1)),
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    version         INTEGER NOT NULL DEFAULT 1,
    -- Only members of the space take part here, also when the space is open to
    -- whoever is in a channel.
    members_only    INTEGER NOT NULL DEFAULT 0 CHECK (members_only IN (0, 1)),
    UNIQUE (platform, installation, channel_id, topic_id),
    -- Slack answers mentions only; no setting can change that.
    CHECK (platform <> 'slack' OR reply_triggers = 0)
) STRICT;
INSERT INTO chat_bindings_new (
    id, platform, installation, channel_id, topic_id, name, space_id, enabled, reply_triggers, allow_proposals, allow_foreign,
    inquiry_access, notify, created_by, created_at, updated_at, version)
SELECT
    id, platform, installation, channel_id, topic_id, name, space_id, enabled, reply_triggers, allow_proposals, allow_foreign,
    inquiry_access, notify, created_by, created_at, updated_at, version
FROM chat_bindings;
DROP TABLE chat_bindings;
ALTER TABLE chat_bindings_new RENAME TO chat_bindings;
CREATE INDEX chat_bindings_space ON chat_bindings (space_id);

CREATE TABLE tasks_new (
    seq                INTEGER PRIMARY KEY, -- also the row of task_search
    id                 TEXT NOT NULL UNIQUE,
    space_id           TEXT NOT NULL REFERENCES spaces (id),
    number             INTEGER NOT NULL,
    task_key           TEXT NOT NULL UNIQUE,
    title              TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    type               TEXT NOT NULL,
    priority           TEXT NOT NULL,
    suggested_priority TEXT NOT NULL,
    labels             TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(labels)),
    acceptance         TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(acceptance)),
    state              TEXT NOT NULL CHECK (state IN ('proposed', 'needs_information', 'ready', 'accepted', 'in_spaceman', 'done',
        'rejected', 'duplicate', 'withdrawn', 'archived')),
    revision           INTEGER NOT NULL DEFAULT 1,
    approved_revision  INTEGER,
    duplicate_of       TEXT REFERENCES tasks (id),
    reviewer_id        TEXT REFERENCES users (id) ON DELETE SET NULL,
    requester_user     TEXT REFERENCES users (id) ON DELETE SET NULL,
    requester_identity TEXT REFERENCES external_identities (id) ON DELETE SET NULL,
    requester_name     TEXT NOT NULL,
    source             TEXT NOT NULL,
    source_url         TEXT NOT NULL DEFAULT '',
    source_message     TEXT NOT NULL DEFAULT '',
    conversation_id    TEXT,
    origin_key         TEXT UNIQUE,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    version            INTEGER NOT NULL DEFAULT 1,
    -- When a task was closed: its files are kept for a time after that. updated_at
    -- would not do, a comment changes it.
    closed_at          INTEGER,
    UNIQUE (space_id, number)
) STRICT;
INSERT INTO tasks_new (
    seq, id, space_id, number, task_key, title, description, type, priority, suggested_priority, labels, acceptance, state, revision,
    approved_revision, duplicate_of, reviewer_id, requester_user, requester_identity, requester_name, source, source_url, source_message,
    conversation_id, origin_key, created_at, updated_at, version, closed_at)
SELECT
    seq, id, space_id, number, task_key, title, description, type, priority, suggested_priority, labels, acceptance, state, revision,
    approved_revision, duplicate_of, reviewer_id, requester_user, requester_identity, requester_name, source, source_url, source_message,
    conversation_id, origin_key, created_at, updated_at, version, closed_at
FROM tasks;
DROP TABLE tasks;
ALTER TABLE tasks_new RENAME TO tasks;
CREATE INDEX tasks_state ON tasks (space_id, state, updated_at);
CREATE INDEX tasks_requester ON tasks (requester_user);
CREATE INDEX tasks_identity ON tasks (requester_identity);
CREATE INDEX tasks_conversation ON tasks (conversation_id);

CREATE TABLE conversations_new (
    id           TEXT PRIMARY KEY,
    platform     TEXT NOT NULL,
    installation TEXT NOT NULL DEFAULT '',
    channel_id   TEXT NOT NULL DEFAULT '',
    thread_id    TEXT NOT NULL,
    space_id     TEXT REFERENCES spaces (id) ON DELETE CASCADE,
    private      INTEGER NOT NULL CHECK (private IN (0, 1)),
    user_id      TEXT REFERENCES users (id) ON DELETE CASCADE,
    identity_id  TEXT REFERENCES external_identities (id) ON DELETE CASCADE,
    title        TEXT NOT NULL DEFAULT '',
    url          TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    UNIQUE (platform, installation, channel_id, thread_id)
) STRICT;
INSERT INTO conversations_new (
    id, platform, installation, channel_id, thread_id, space_id, private, user_id, identity_id, title, url, created_at, updated_at)
SELECT
    id, platform, installation, channel_id, thread_id, space_id, private, user_id, identity_id, title, url, created_at, updated_at
FROM conversations;
DROP TABLE conversations;
ALTER TABLE conversations_new RENAME TO conversations;
CREATE INDEX conversations_space ON conversations (space_id, updated_at);
CREATE INDEX conversations_user ON conversations (user_id, updated_at);

-- Where the connection to a platform that can go on after a restart was.
CREATE TABLE IF NOT EXISTS chat_sessions (
    platform     TEXT NOT NULL,
    installation TEXT NOT NULL,
    session_id   TEXT NOT NULL,
    resume_url   TEXT NOT NULL,
    sequence     INTEGER NOT NULL,
    intents      INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (platform, installation)
) STRICT;

COMMIT;
PRAGMA foreign_keys = ON;
