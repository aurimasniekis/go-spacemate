-- Files an agent handed over in SpaceMan for the requester of a task
-- (requester_files). Only reviewers see them, their names and their captions.
--
-- A row follows what SpaceMan lists. One that it does not list any more was
-- taken back: it is hidden since gone_at, returns when it is listed again, and
-- goes after some days. waiting: still to be fetched, reason says why not yet;
-- stored: file_id is the copy; refused: it is not fetched, and reason says why.
-- wrong counts the downloads that were not what SpaceMan announced. missed: the
-- download found nothing, and is not tried before SpaceMan lists it again.
-- upstream_task is the task in SpaceMan it was handed over for: only an answer
-- about that one can say that it was taken back.
CREATE TABLE task_handovers (
    task_id         TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    attachment_id   TEXT NOT NULL, -- in SpaceMan
    upstream_task   TEXT NOT NULL, -- in SpaceMan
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
    wrong           INTEGER NOT NULL DEFAULT 0,
    gone_at         INTEGER,
    missed          INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (task_id, attachment_id)
) STRICT;
CREATE INDEX task_handovers_file ON task_handovers (file_id);
CREATE INDEX task_handovers_due ON task_handovers (state, next_attempt_at);
