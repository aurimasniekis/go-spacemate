-- Spaces: the selected SpaceMan spaces and who may do what in them.
CREATE TABLE spaces (
    id                 TEXT PRIMARY KEY,
    connection         TEXT NOT NULL DEFAULT 'primary',
    upstream_id        TEXT NOT NULL,
    slug               TEXT NOT NULL UNIQUE,
    name               TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    icon               TEXT NOT NULL DEFAULT '',
    color              TEXT NOT NULL DEFAULT '',
    task_prefix        TEXT NOT NULL UNIQUE,
    enabled            INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    participation      TEXT NOT NULL DEFAULT 'members_only' CHECK (participation IN ('members_only', 'channel_participants')),
    allow_proposals    INTEGER NOT NULL DEFAULT 1 CHECK (allow_proposals IN (0, 1)),
    inquiry_access     TEXT NOT NULL DEFAULT 'board_only'
        CHECK (inquiry_access IN ('disabled', 'board_only', 'project_summary', 'documentation', 'technical_read_only')),
    instructions       TEXT NOT NULL DEFAULT '',
    knowledge          TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(knowledge)),
    notifications      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(notifications)),
    last_number        INTEGER NOT NULL DEFAULT 0,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    version            INTEGER NOT NULL DEFAULT 1,
    UNIQUE (connection, upstream_id)
) STRICT;

CREATE TABLE space_members (
    space_id   TEXT NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('viewer', 'contributor', 'manager')),
    created_at INTEGER NOT NULL,
    PRIMARY KEY (space_id, user_id)
) STRICT;
CREATE INDEX space_members_user ON space_members (user_id);

-- What an API token may do beyond its permissions: an MCP client of one team
-- should not see every space its owner sees.
CREATE TABLE client_policies (
    token_id          TEXT PRIMARY KEY,
    user_id           TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    space_ids         TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(space_ids)),
    inquiry_access    TEXT NOT NULL DEFAULT 'board_only',
    requests_per_hour INTEGER NOT NULL DEFAULT 0,
    updated_at        INTEGER NOT NULL
) STRICT;

-- People on chat platforms, known by the platform's immutable ID.
CREATE TABLE external_identities (
    id           TEXT PRIMARY KEY,
    platform     TEXT NOT NULL CHECK (platform IN ('slack', 'telegram')),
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
    UNIQUE (platform, installation, external_id)
) STRICT;
CREATE INDEX external_identities_user ON external_identities (user_id);

-- One-time codes that link a chat identity to an account.
CREATE TABLE identity_link_codes (
    digest     BLOB PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
) STRICT;

-- Channels, groups and topics. space_id is NULL until somebody assigns one.
CREATE TABLE chat_bindings (
    id              TEXT PRIMARY KEY,
    platform        TEXT NOT NULL CHECK (platform IN ('slack', 'telegram')),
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
    UNIQUE (platform, installation, channel_id, topic_id),
    -- Slack answers mentions only; no setting can change that.
    CHECK (platform <> 'slack' OR reply_triggers = 0)
) STRICT;
CREATE INDEX chat_bindings_space ON chat_bindings (space_id);

-- The board.
CREATE TABLE tasks (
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
    source             TEXT NOT NULL CHECK (source IN ('web', 'api', 'mcp', 'slack', 'telegram')),
    source_url         TEXT NOT NULL DEFAULT '',
    source_message     TEXT NOT NULL DEFAULT '',
    conversation_id    TEXT,
    origin_key         TEXT UNIQUE,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    version            INTEGER NOT NULL DEFAULT 1,
    UNIQUE (space_id, number)
) STRICT;
CREATE INDEX tasks_state ON tasks (space_id, state, updated_at);
CREATE INDEX tasks_requester ON tasks (requester_user);
CREATE INDEX tasks_identity ON tasks (requester_identity);
CREATE INDEX tasks_conversation ON tasks (conversation_id);

-- Every key a task has had. A key is never given to another task, and one from
-- before a move to another space still finds the task.
CREATE TABLE task_keys (
    task_key TEXT PRIMARY KEY,
    task_id  TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE
) STRICT;

CREATE TABLE task_revisions (
    task_id     TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    revision    INTEGER NOT NULL,
    space_id    TEXT NOT NULL,
    title       TEXT NOT NULL,
    description TEXT NOT NULL,
    type        TEXT NOT NULL,
    priority    TEXT NOT NULL,
    labels      TEXT NOT NULL,
    acceptance  TEXT NOT NULL,
    author      TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (task_id, revision)
) STRICT;
CREATE TRIGGER task_revisions_immutable BEFORE UPDATE ON task_revisions
BEGIN SELECT RAISE(ABORT, 'revisions are immutable'); END;

CREATE TABLE task_comments (
    id         TEXT PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    space_id   TEXT NOT NULL, -- where it was written: a moved task leaves its discussion behind
    kind       TEXT NOT NULL CHECK (kind IN ('comment', 'question', 'activity')),
    author     TEXT NOT NULL,
    author_id  TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX task_comments_task ON task_comments (task_id, created_at);

CREATE TABLE task_reviews (
    id             TEXT PRIMARY KEY,
    task_id        TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    revision       INTEGER NOT NULL,
    decision       TEXT NOT NULL CHECK (decision IN ('approved', 'information_requested', 'rejected', 'duplicate', 'moved')),
    reviewer_id    TEXT NOT NULL,
    reviewer_name  TEXT NOT NULL,
    space_id       TEXT NOT NULL,
    priority       TEXT NOT NULL,
    comment        TEXT NOT NULL DEFAULT '',
    correlation_id TEXT NOT NULL,
    created_at     INTEGER NOT NULL
) STRICT;
CREATE INDEX task_reviews_task ON task_reviews (task_id, created_at);
CREATE INDEX task_reviews_decision ON task_reviews (decision, created_at);

-- One intended inbox item for each approved revision.
CREATE TABLE deliveries (
    id               TEXT PRIMARY KEY,
    task_id          TEXT NOT NULL REFERENCES tasks (id),
    revision         INTEGER NOT NULL,
    review_id        TEXT NOT NULL REFERENCES task_reviews (id),
    connection       TEXT NOT NULL,
    upstream_space   TEXT NOT NULL,
    correlation_id   TEXT NOT NULL UNIQUE,
    title            TEXT NOT NULL,
    body             TEXT NOT NULL,
    urgency          TEXT NOT NULL,
    state            TEXT NOT NULL CHECK (state IN ('pending', 'delivering', 'delivered', 'retrying', 'uncertain', 'failed')),
    attempts         INTEGER NOT NULL DEFAULT 0,
    first_attempt_at INTEGER,
    credential       TEXT NOT NULL DEFAULT '',
    next_attempt_at  INTEGER NOT NULL,
    needs_admin      INTEGER NOT NULL DEFAULT 0 CHECK (needs_admin IN (0, 1)),
    last_error       TEXT NOT NULL DEFAULT '',
    inbox_item_id    TEXT NOT NULL DEFAULT '',
    delivered_at     INTEGER,
    upstream_state   TEXT NOT NULL DEFAULT 'unknown',
    upstream_reason  TEXT NOT NULL DEFAULT '',
    checked_at       INTEGER,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    UNIQUE (task_id, revision)
) STRICT;
CREATE INDEX deliveries_due ON deliveries (state, next_attempt_at);

CREATE TABLE upstream_references (
    delivery_id TEXT NOT NULL REFERENCES deliveries (id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    ref_id      TEXT NOT NULL,
    title       TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT '',
    checked_at  INTEGER NOT NULL,
    PRIMARY KEY (delivery_id, kind, ref_id)
) STRICT;

-- Conversations of every platform.
CREATE TABLE conversations (
    id           TEXT PRIMARY KEY,
    platform     TEXT NOT NULL CHECK (platform IN ('web', 'slack', 'telegram')),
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
CREATE INDEX conversations_space ON conversations (space_id, updated_at);
CREATE INDEX conversations_user ON conversations (user_id, updated_at);

CREATE TABLE conversation_messages (
    seq             INTEGER PRIMARY KEY,
    conversation_id TEXT NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    external_id     TEXT NOT NULL,
    author_id       TEXT NOT NULL,
    author_name     TEXT NOT NULL,
    author_kind     TEXT NOT NULL CHECK (author_kind IN ('human', 'assistant', 'bot')),
    kind            TEXT NOT NULL CHECK (kind IN ('trigger', 'context', 'answer', 'notice')),
    content         TEXT NOT NULL,
    reply_to        TEXT NOT NULL DEFAULT '',
    sent_at         INTEGER NOT NULL,
    stored_at       INTEGER NOT NULL,
    UNIQUE (conversation_id, external_id)
) STRICT;

CREATE TABLE conversation_summaries (
    conversation_id TEXT NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    source_hash     TEXT NOT NULL,
    first_message   TEXT NOT NULL,
    last_message    TEXT NOT NULL,
    messages        INTEGER NOT NULL,
    summary         TEXT NOT NULL,
    created_at      INTEGER NOT NULL,
    PRIMARY KEY (conversation_id, source_hash)
) STRICT;

-- One explicit request to the assistant. dedupe_key makes a message that the
-- platform delivers twice one invocation.
CREATE TABLE invocations (
    id              TEXT PRIMARY KEY,
    seq             INTEGER NOT NULL UNIQUE,
    dedupe_key      TEXT NOT NULL UNIQUE,
    conversation_id TEXT NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    requester       TEXT NOT NULL, -- account or chat identity, for limits
    space_id        TEXT NOT NULL DEFAULT '',
    request         TEXT NOT NULL CHECK (json_valid(request)),
    state           TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done', 'failed', 'canceled')),
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,
    answer          TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    history_note    TEXT NOT NULL DEFAULT '',
    model           TEXT NOT NULL DEFAULT '',
    turns           INTEGER NOT NULL DEFAULT 0,
    input_tokens    INTEGER NOT NULL DEFAULT 0,
    output_tokens   INTEGER NOT NULL DEFAULT 0,
    cost_usd        REAL NOT NULL DEFAULT 0,
    duration_ms     INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    finished_at     INTEGER
) STRICT;
CREATE INDEX invocations_open ON invocations (state, next_attempt_at);
CREATE INDEX invocations_requester ON invocations (requester, created_at);
CREATE INDEX invocations_space ON invocations (space_id, created_at);
CREATE INDEX invocations_conversation ON invocations (conversation_id, seq);

CREATE TABLE assistant_tool_calls (
    id            INTEGER PRIMARY KEY,
    invocation_id TEXT NOT NULL REFERENCES invocations (id) ON DELETE CASCADE,
    tool          TEXT NOT NULL,
    outcome       TEXT NOT NULL,
    duration_ms   INTEGER NOT NULL,
    at            INTEGER NOT NULL
) STRICT;
CREATE INDEX assistant_tool_calls_invocation ON assistant_tool_calls (invocation_id);

-- Messages to chat platforms, sent by a worker.
CREATE TABLE outgoing_messages (
    id              TEXT PRIMARY KEY,
    seq             INTEGER NOT NULL UNIQUE,
    dedupe_key      TEXT NOT NULL UNIQUE,
    platform        TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('answer', 'notice')),
    conversation_id TEXT REFERENCES conversations (id) ON DELETE CASCADE,
    task_id         TEXT REFERENCES tasks (id) ON DELETE CASCADE,
    destination     TEXT NOT NULL CHECK (json_valid(destination)),
    body            TEXT NOT NULL,
    state           TEXT NOT NULL CHECK (state IN ('pending', 'sending', 'sent', 'failed', 'dropped')),
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,
    last_error      TEXT NOT NULL DEFAULT '',
    external_id     TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    sent_at         INTEGER
) STRICT;
CREATE INDEX outgoing_due ON outgoing_messages (state, next_attempt_at);

-- What a person should know, inside the application.
CREATE TABLE notifications (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    task_id    TEXT REFERENCES tasks (id) ON DELETE CASCADE,
    text       TEXT NOT NULL,
    read_at    INTEGER,
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX notifications_user ON notifications (user_id, created_at);

-- Full-text search over tasks and their comments; rowid is tasks.seq.
CREATE VIRTUAL TABLE task_search USING fts5 (task_key, title, description, comments, tokenize = 'porter unicode61');
