-- Files an agent handed over in SpaceMan for the requester of a task
-- (requester_files). Only reviewers see them, their names and their captions.
--
-- A row follows what SpaceMan lists: one that it does not list any more was
-- taken back, and goes. waiting: still to be fetched, reason says why not yet;
-- stored: file_id is the copy; refused: it is never fetched, and reason says why.
CREATE TABLE task_handovers (
    task_id         TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    attachment_id   TEXT NOT NULL, -- in SpaceMan
    name            TEXT NOT NULL,
    size            INTEGER NOT NULL, -- as SpaceMan said, as is sha256
    sha256          TEXT NOT NULL,
    caption         TEXT NOT NULL,
    handed_over_at  INTEGER NOT NULL,
    state           TEXT NOT NULL CHECK (state IN ('waiting', 'stored', 'refused')),
    reason          TEXT NOT NULL DEFAULT '',
    file_id         TEXT REFERENCES files (id),
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL DEFAULT 0,
    seen_at         INTEGER NOT NULL,
    PRIMARY KEY (task_id, attachment_id)
) STRICT;
CREATE INDEX task_handovers_file ON task_handovers (file_id);
CREATE INDEX task_handovers_due ON task_handovers (state, next_attempt_at);
