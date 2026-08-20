CREATE TABLE users (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL COLLATE NOCASE UNIQUE,
    nickname      TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    department    TEXT NOT NULL DEFAULT 'market' CHECK (department IN ('technology', 'business', 'market')),
    disabled      INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0, 1)),
    auth_version  INTEGER NOT NULL DEFAULT 1 CHECK (auth_version > 0),
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE sessions (
    token_hash          BLOB PRIMARY KEY CHECK (length(token_hash) = 32),
    csrf_hash           BLOB NOT NULL CHECK (length(csrf_hash) = 32),
    user_id             TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    auth_version        INTEGER NOT NULL,
    created_at          INTEGER NOT NULL,
    last_seen_at        INTEGER NOT NULL,
    idle_expires_at     INTEGER NOT NULL,
    absolute_expires_at INTEGER NOT NULL,
    CHECK (idle_expires_at <= absolute_expires_at)
) STRICT;

CREATE INDEX sessions_user_id_idx ON sessions(user_id);
CREATE INDEX sessions_expiry_idx ON sessions(absolute_expires_at, idle_expires_at);

CREATE TABLE conversations (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title                TEXT NOT NULL DEFAULT '',
    openclaw_session_key TEXT NOT NULL UNIQUE,
    agent_id             TEXT NOT NULL DEFAULT 'lan-assistant' CHECK (agent_id IN ('lan-technology', 'lan-business', 'lan-assistant')),
    archived             INTEGER NOT NULL DEFAULT 0 CHECK (archived IN (0, 1)),
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL
) STRICT;

CREATE INDEX conversations_user_updated_idx ON conversations(user_id, updated_at DESC);

CREATE TABLE messages (
    id                   TEXT PRIMARY KEY,
    conversation_id      TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    role                 TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
    content              TEXT NOT NULL,
    status               TEXT NOT NULL DEFAULT 'completed' CHECK (status IN ('pending', 'streaming', 'completed', 'failed', 'cancelled')),
    openclaw_response_id TEXT,
    created_at           INTEGER NOT NULL
) STRICT;

CREATE INDEX messages_conversation_created_idx ON messages(conversation_id, created_at, id);

CREATE UNIQUE INDEX conversations_id_user_idx ON conversations(id, user_id);

CREATE TABLE attachments (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id TEXT NOT NULL,
    message_id      TEXT REFERENCES messages(id) ON DELETE SET NULL,
    display_name    TEXT NOT NULL,
    extension       TEXT NOT NULL,
    media_type      TEXT NOT NULL,
    size_bytes      INTEGER NOT NULL CHECK (size_bytes > 0),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    relative_path   TEXT NOT NULL UNIQUE,
    processing_mode TEXT NOT NULL CHECK (processing_mode IN ('direct', 'extractable', 'stored_only')),
    warning         TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    attached_at     INTEGER,
    FOREIGN KEY (conversation_id, user_id)
        REFERENCES conversations(id, user_id) ON DELETE CASCADE
) STRICT;

CREATE INDEX attachments_conversation_created_idx
    ON attachments(conversation_id, created_at, id);
CREATE INDEX attachments_user_created_idx
    ON attachments(user_id, created_at, id);
CREATE INDEX attachments_message_idx ON attachments(message_id);

CREATE TABLE audit_events (
    id            TEXT PRIMARY KEY,
    occurred_at   INTEGER NOT NULL,
    actor_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    event_type    TEXT NOT NULL,
    outcome       TEXT NOT NULL CHECK (outcome IN ('success', 'failure')),
    client_ip     TEXT NOT NULL DEFAULT '',
    resource_id   TEXT NOT NULL DEFAULT '',
    error_code    TEXT NOT NULL DEFAULT '',
    details       TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX audit_events_occurred_idx ON audit_events(occurred_at DESC);
CREATE INDEX audit_events_actor_idx ON audit_events(actor_user_id, occurred_at DESC);

CREATE TABLE tasks (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title                TEXT NOT NULL,
    prompt               TEXT NOT NULL,
    status               TEXT NOT NULL CHECK (status IN ('draft', 'queued', 'running', 'completed', 'failed', 'cancelled', 'interrupted')),
    progress             TEXT NOT NULL DEFAULT '',
    result_text          TEXT NOT NULL DEFAULT '',
    error_code           TEXT NOT NULL DEFAULT '',
    error_message        TEXT NOT NULL DEFAULT '',
    openclaw_session_key TEXT NOT NULL UNIQUE,
    agent_id             TEXT NOT NULL DEFAULT 'lan-assistant' CHECK (agent_id IN ('lan-technology', 'lan-business', 'lan-assistant')),
    retry_of_task_id     TEXT REFERENCES tasks(id) ON DELETE SET NULL,
	run_prompt           TEXT NOT NULL DEFAULT '',
	attempt_count        INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL,
    queued_at            INTEGER,
    started_at           INTEGER,
    finished_at          INTEGER
) STRICT;

CREATE UNIQUE INDEX tasks_id_user_idx ON tasks(id, user_id);
CREATE INDEX tasks_user_updated_idx ON tasks(user_id, updated_at DESC, id);
CREATE INDEX tasks_queue_idx ON tasks(status, queued_at, id);

CREATE TABLE task_attempts (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id       TEXT NOT NULL,
    sequence      INTEGER NOT NULL CHECK (sequence > 0),
    prompt        TEXT NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('completed', 'failed', 'cancelled', 'interrupted')),
    result_text   TEXT NOT NULL DEFAULT '',
    error_code    TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL,
    FOREIGN KEY (task_id, user_id) REFERENCES tasks(id, user_id) ON DELETE CASCADE,
    UNIQUE (task_id, sequence)
) STRICT;

CREATE INDEX task_attempts_task_sequence_idx ON task_attempts(task_id, sequence DESC);

CREATE TABLE task_inputs (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id         TEXT NOT NULL,
    display_name    TEXT NOT NULL,
    extension       TEXT NOT NULL,
    media_type      TEXT NOT NULL,
    size_bytes      INTEGER NOT NULL CHECK (size_bytes > 0),
    sha256          TEXT NOT NULL CHECK (length(sha256) = 64),
    relative_path   TEXT NOT NULL UNIQUE,
    processing_mode TEXT NOT NULL CHECK (processing_mode IN ('direct', 'extractable', 'stored_only')),
    warning         TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    FOREIGN KEY (task_id, user_id) REFERENCES tasks(id, user_id) ON DELETE CASCADE
) STRICT;

CREATE INDEX task_inputs_task_created_idx ON task_inputs(task_id, created_at, id);
CREATE INDEX task_inputs_user_idx ON task_inputs(user_id);

CREATE TABLE task_outputs (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id       TEXT NOT NULL,
    display_name  TEXT NOT NULL,
    extension     TEXT NOT NULL,
    media_type    TEXT NOT NULL,
    size_bytes    INTEGER NOT NULL CHECK (size_bytes > 0),
    sha256        TEXT NOT NULL CHECK (length(sha256) = 64),
    relative_path TEXT NOT NULL UNIQUE,
    created_at    INTEGER NOT NULL,
    FOREIGN KEY (task_id, user_id) REFERENCES tasks(id, user_id) ON DELETE CASCADE
) STRICT;

CREATE INDEX task_outputs_task_created_idx ON task_outputs(task_id, created_at, id);
CREATE INDEX task_outputs_user_idx ON task_outputs(user_id);

CREATE TABLE user_memories (
    user_id        TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    version        INTEGER NOT NULL DEFAULT 0 CHECK (version >= 0),
    auto_enabled   INTEGER NOT NULL DEFAULT 1 CHECK (auto_enabled IN (0, 1)),
    pending_turns  INTEGER NOT NULL DEFAULT 0 CHECK (pending_turns >= 0),
    force_requested INTEGER NOT NULL DEFAULT 0 CHECK (force_requested IN (0, 1)),
    requested_at   INTEGER,
    content_sha256 TEXT NOT NULL DEFAULT '' CHECK (content_sha256 = '' OR length(content_sha256) = 64),
    updated_at     INTEGER,
    generated_at   INTEGER
) STRICT;

CREATE INDEX user_memories_pending_idx
    ON user_memories(force_requested DESC, pending_turns DESC, requested_at);

PRAGMA user_version = 7;
