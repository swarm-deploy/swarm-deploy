-- +goose Up
CREATE TABLE IF NOT EXISTS assistant_chats (
    id TEXT NOT NULL PRIMARY KEY,
    title TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL CHECK (typeof(created_at) = 'integer'),
    updated_at TIMESTAMP NOT NULL CHECK (typeof(updated_at) = 'integer'),
    input_tokens INTEGER,
    output_tokens INTEGER,
    total_tokens INTEGER,
    created_by TEXT,
    unread BOOLEAN NOT NULL DEFAULT FALSE,
    primary_artifact TEXT,
    read_only BOOLEAN NOT NULL DEFAULT FALSE,
    incident_investigation BOOLEAN NOT NULL DEFAULT FALSE,
    CHECK (
        (input_tokens IS NULL AND output_tokens IS NULL AND total_tokens IS NULL)
        OR (input_tokens IS NOT NULL AND output_tokens IS NOT NULL AND total_tokens IS NOT NULL)
    )
);
CREATE INDEX IF NOT EXISTS idx_chat_updated ON assistant_chats(updated_at DESC, id);

CREATE TABLE IF NOT EXISTS assistant_turns (
    chat_id TEXT NOT NULL REFERENCES assistant_chats(id) ON DELETE CASCADE,
    sequence INTEGER NOT NULL,
    payload TEXT NOT NULL CHECK (json_valid(payload)),
    created_at TIMESTAMP CHECK (created_at IS NULL OR typeof(created_at) = 'integer'),
    PRIMARY KEY (chat_id, sequence)
);

CREATE TABLE IF NOT EXISTS assistant_rag_embeddings (
    stack TEXT NOT NULL,
    service TEXT NOT NULL,
    embedding_model TEXT NOT NULL,
    document_version INTEGER NOT NULL,
    document_hash TEXT NOT NULL,
    dimensions INTEGER NOT NULL CHECK (dimensions > 0),
    embedding TEXT NOT NULL CHECK (json_valid(embedding)),
    updated_at TIMESTAMP NOT NULL CHECK (typeof(updated_at) = 'integer'),
    endpoint_hash TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (stack, service)
);

CREATE TABLE IF NOT EXISTS assistant_rag_metadata (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    embedding_model TEXT NOT NULL,
    endpoint_hash TEXT NOT NULL,
    document_version INTEGER NOT NULL,
    dimensions INTEGER NOT NULL CHECK (dimensions > 0)
);

CREATE TABLE IF NOT EXISTS assistant_artifacts (
    id TEXT NOT NULL PRIMARY KEY,
    chat_id TEXT NOT NULL REFERENCES assistant_chats(id) ON DELETE CASCADE,
    turn_sequence INTEGER,
    type TEXT NOT NULL,
    logical_key TEXT,
    label TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    search_text TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    payload TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(payload) AND json_type(payload) = 'object'),
    occurred_at TIMESTAMP CHECK (occurred_at IS NULL OR typeof(occurred_at) = 'integer'),
    created_at TIMESTAMP CHECK (created_at IS NULL OR typeof(created_at) = 'integer'),
    updated_at TIMESTAMP CHECK (updated_at IS NULL OR typeof(updated_at) = 'integer'),
    UNIQUE(chat_id, type, logical_key)
);

CREATE INDEX IF NOT EXISTS idx_assistant_artifacts_type_time
    ON assistant_artifacts(type, occurred_at DESC, created_at DESC, id);

CREATE INDEX IF NOT EXISTS idx_assistant_artifacts_chat_turn
    ON assistant_artifacts(chat_id, turn_sequence, id);

CREATE TABLE IF NOT EXISTS assistant_artifact_resources (
    artifact_id TEXT NOT NULL REFERENCES assistant_artifacts(id) ON DELETE CASCADE,
    stack TEXT NOT NULL,
    service TEXT NOT NULL,
    PRIMARY KEY(artifact_id, stack, service)
);

CREATE INDEX IF NOT EXISTS idx_assistant_artifact_resources_stack_service
    ON assistant_artifact_resources(stack, service, artifact_id);

-- +goose Down
DROP TABLE assistant_artifact_resources;
DROP TABLE assistant_artifacts;
DROP TABLE assistant_rag_metadata;
DROP TABLE assistant_rag_embeddings;
DROP TABLE assistant_turns;
DROP INDEX idx_chat_updated;
DROP TABLE assistant_chats;
