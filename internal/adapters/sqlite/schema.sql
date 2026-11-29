CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL);
INSERT INTO schema_version SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM schema_version);

CREATE TABLE IF NOT EXISTS users (
    id           TEXT PRIMARY KEY,
    oidc_subject TEXT
);

CREATE TABLE IF NOT EXISTS libraries (
    user_id  TEXT NOT NULL REFERENCES users(id),
    id       TEXT NOT NULL,
    position INTEGER NOT NULL,
    name     TEXT NOT NULL,
    sources  TEXT NOT NULL, -- JSON array
    labels   TEXT NOT NULL, -- JSON array
    status   INTEGER NOT NULL,
    sort     TEXT NOT NULL, -- JSON array of {Field, Desc}
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS documents (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id),
    source      TEXT NOT NULL,
    upstream_id TEXT NOT NULL,
    title       TEXT NOT NULL,
    site        TEXT NOT NULL,
    lang        TEXT NOT NULL,
    description TEXT NOT NULL,
    authors     TEXT NOT NULL, -- JSON array
    labels      TEXT NOT NULL, -- JSON array
    added_at    TEXT NOT NULL, -- RFC 3339
    file        TEXT NOT NULL,
    file_size   INTEGER NOT NULL,
    deleted     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS documents_user ON documents(user_id);

CREATE TABLE IF NOT EXISTS states (
    doc_id          TEXT PRIMARY KEY REFERENCES documents(id),
    cycle           INTEGER NOT NULL,
    status          INTEGER NOT NULL,
    pos_format      INTEGER NOT NULL,
    pos_file        TEXT NOT NULL,
    pos_spine       INTEGER NOT NULL,
    pos_fraction    REAL NOT NULL,
    pos_approximate INTEGER NOT NULL,
    pos_rev         INTEGER NOT NULL,
    pos_write_id    TEXT NOT NULL,
    writer_kind     INTEGER NOT NULL,
    writer_id       TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS cycle_tokens (
    doc_id TEXT NOT NULL REFERENCES documents(id),
    token  TEXT NOT NULL,
    cycle  INTEGER NOT NULL,
    PRIMARY KEY (doc_id, token)
);

CREATE TABLE IF NOT EXISTS echoes (
    doc_id         TEXT PRIMARY KEY REFERENCES documents(id),
    echo_confirmed TEXT NOT NULL, -- upstream.Raw, '' when never seen
    echo_pending   TEXT NULL      -- NULL: no pending push
);

-- INSERT OR REPLACE gives a requeued document a new seq; AUTOINCREMENT never reuses one.
CREATE TABLE IF NOT EXISTS outbound (
    seq    INTEGER PRIMARY KEY AUTOINCREMENT,
    doc_id TEXT NOT NULL UNIQUE REFERENCES documents(id)
);

CREATE TABLE IF NOT EXISTS devices (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id),
    name        TEXT NOT NULL,
    client_type TEXT NOT NULL,
    token_hash  TEXT NOT NULL UNIQUE -- sha256 hex of the device token
);

CREATE TABLE IF NOT EXISTS applied_updates (
    device_id TEXT NOT NULL REFERENCES devices(id),
    update_id TEXT NOT NULL,
    PRIMARY KEY (device_id, update_id)
);

CREATE TABLE IF NOT EXISTS cursors (
    user_id TEXT NOT NULL REFERENCES users(id),
    source  TEXT NOT NULL,
    time    TEXT NOT NULL, -- RFC 3339
    retry   TEXT NOT NULL, -- JSON list of upstream IDs to retry
    PRIMARY KEY (user_id, source)
);
