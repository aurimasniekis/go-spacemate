-- What the agents wrote at the end of a task, without credentials. It is written
-- for the space in SpaceMan, so only reviewers see it.
CREATE TABLE task_results (
    task_id         TEXT PRIMARY KEY REFERENCES tasks (id) ON DELETE CASCADE,
    body            TEXT NOT NULL,
    secrets_removed INTEGER NOT NULL DEFAULT 0 CHECK (secrets_removed IN (0, 1)),
    received_at     INTEGER NOT NULL
) STRICT;

-- 1: a refused item already made SpaceMate upload its files again. Once is
-- enough; after that a reviewer looks.
ALTER TABLE deliveries ADD COLUMN renewed INTEGER NOT NULL DEFAULT 0 CHECK (renewed IN (0, 1));

-- What a reviewer let the requester know of it. number is what makes a release
-- happen once: whoever releases says how many there were. place names where the
-- reviewer saw that it goes, and it is posted there or not at all.
--
-- waiting: in outgoing_messages, as release:<id>:<posts>; unclear: it may have
-- been posted, and a person decides; not_posted: there is no place for it.
CREATE TABLE task_releases (
    id            TEXT PRIMARY KEY,
    task_id       TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    number        INTEGER NOT NULL,
    body          TEXT NOT NULL,
    released_by   TEXT NOT NULL,
    released_name TEXT NOT NULL,
    state         TEXT NOT NULL CHECK (state IN ('waiting', 'posted', 'unclear', 'failed', 'not_posted')),
    reason        TEXT NOT NULL DEFAULT '',
    posts         INTEGER NOT NULL DEFAULT 1,
    place         TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    UNIQUE (task_id, number)
) STRICT;
