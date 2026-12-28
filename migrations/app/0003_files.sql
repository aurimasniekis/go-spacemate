-- Files of conversations and tasks. Only internal/files knows where the content
-- is, so moving it out of the database later is one more migration.
--
-- kind says what may be done with a file and comes from its content, never from
-- its name: image is a PNG, JPEG, GIF or WebP that was decoded once, shown inline
-- and given to the assistant; text is UTF-8 and can be read; other is only
-- offered as a download.
--
-- waiting: announced by a chat platform and not fetched yet; refused: not taken,
-- failed: could not be fetched, both without content; removed: was stored, and
-- its content is gone. reason is a word for the program, such as too_large. It
-- also says why an image is kept as other.
CREATE TABLE files (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    media_type      TEXT NOT NULL DEFAULT '',
    kind            TEXT NOT NULL DEFAULT 'other' CHECK (kind IN ('image', 'text', 'other')),
    size            INTEGER NOT NULL DEFAULT 0, -- of the content; before it is there, what the platform says
    preview_size    INTEGER NOT NULL DEFAULT 0, -- 0: the content is its own preview, or there is none
    sha256          TEXT NOT NULL DEFAULT '',
    width           INTEGER NOT NULL DEFAULT 0, -- of an image, the right way up
    height          INTEGER NOT NULL DEFAULT 0,
    state           TEXT NOT NULL CHECK (state IN ('waiting', 'stored', 'refused', 'failed', 'removed')),
    reason          TEXT NOT NULL DEFAULT '',
    -- 1: location data (image) or credentials (text) were looked for and removed.
    checked         INTEGER NOT NULL DEFAULT 0 CHECK (checked IN (0, 1)),
    secrets_removed INTEGER NOT NULL DEFAULT 0,
    -- Where it came from: web, slack, telegram, ... No CHECK, because a new one
    -- would need a new table. source_ref is where to fetch it; it is never
    -- returned and is cleared after the download.
    source          TEXT NOT NULL,
    source_ref      TEXT NOT NULL DEFAULT '',
    added_by        TEXT NOT NULL, -- account, or chat identity without one, for limits
    created_at      INTEGER NOT NULL,
    -- An upload that hangs on nothing yet is its uploader's until then. NULL: it
    -- was used, so it goes as soon as nothing refers to it.
    expires_at      INTEGER
) STRICT;
CREATE INDEX files_added ON files (added_by, created_at);

-- preview comes first: SQLite reads a row from its start, and would have to
-- pass the whole content otherwise.
CREATE TABLE file_contents (
    file_id TEXT PRIMARY KEY REFERENCES files (id) ON DELETE CASCADE,
    preview BLOB,
    content BLOB NOT NULL
) STRICT;

-- What refers to a file keeps it: a file cannot be deleted while a row of these
-- tables names it. A table added later belongs into the list in internal/files.
CREATE TABLE message_files (
    message     INTEGER NOT NULL REFERENCES conversation_messages (seq) ON DELETE CASCADE,
    file_id     TEXT NOT NULL REFERENCES files (id),
    position    INTEGER NOT NULL,
    -- The platform's own ID of the file, so a thread read twice stores it once.
    external_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (message, file_id)
) STRICT;
CREATE INDEX message_files_file ON message_files (file_id);
CREATE UNIQUE INDEX message_files_external ON message_files (message, external_id) WHERE external_id <> '';

CREATE TABLE task_files (
    task_id  TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    file_id  TEXT NOT NULL REFERENCES files (id),
    position INTEGER NOT NULL,
    added_by TEXT NOT NULL,
    PRIMARY KEY (task_id, file_id)
) STRICT;
CREATE INDEX task_files_file ON task_files (file_id);

-- The files of an approved revision on their way to SpaceMan, each uploaded with
-- a key of its own before the inbox item is made.
CREATE TABLE delivery_files (
    delivery_id   TEXT NOT NULL REFERENCES deliveries (id) ON DELETE CASCADE,
    file_id       TEXT NOT NULL REFERENCES files (id),
    position      INTEGER NOT NULL,
    upload_key    TEXT NOT NULL UNIQUE,
    attachment_id TEXT NOT NULL DEFAULT '',
    uploaded_at   INTEGER,
    PRIMARY KEY (delivery_id, file_id)
) STRICT;
CREATE INDEX delivery_files_file ON delivery_files (file_id);

-- Files are part of what a reviewer approves: id, name, size and sha256 of each.
ALTER TABLE task_revisions ADD COLUMN files TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(files));

-- When a task was closed: its files are kept for a time after that. updated_at
-- would not do, a comment changes it.
ALTER TABLE tasks ADD COLUMN closed_at INTEGER;
UPDATE tasks SET closed_at = updated_at WHERE state IN ('done', 'rejected', 'duplicate', 'withdrawn', 'archived');
