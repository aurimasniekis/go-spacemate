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

-- The files a reviewer released to the requester, fixed by our ID and hash. Who
-- may see the task sees them from then on, but not one that is withheld.
--
-- A release with files that is on its way is in outgoing_messages as
-- share:<id>:<posts>. waiting: still to be posted; sending: in the request being
-- made, so after a stop nobody knows; unclear: it may have been posted, and a
-- person decides; failed: it was not; withheld: taken back in SpaceMan before it
-- was sent; not_posted: there is no place for it. alone: it was refused together
-- with others or with the text, and goes by itself. external_id is the ID the
-- platform gave it: of an upload that is not shown yet, or of its message.
CREATE TABLE task_release_files (
    release_id  TEXT NOT NULL REFERENCES task_releases (id) ON DELETE CASCADE,
    file_id     TEXT NOT NULL REFERENCES files (id),
    position    INTEGER NOT NULL,
    sha256      TEXT NOT NULL,
    state       TEXT NOT NULL CHECK (state IN ('waiting', 'sending', 'posted', 'unclear', 'failed', 'withheld', 'not_posted')),
    reason      TEXT NOT NULL DEFAULT '',
    alone       INTEGER NOT NULL DEFAULT 0 CHECK (alone IN (0, 1)),
    attempts    INTEGER NOT NULL DEFAULT 0,
    external_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (release_id, file_id)
) STRICT;
CREATE INDEX task_release_files_file ON task_release_files (file_id);
CREATE INDEX task_release_files_external ON task_release_files (external_id) WHERE external_id <> '';
