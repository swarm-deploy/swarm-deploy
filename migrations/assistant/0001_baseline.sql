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

-- +goose Down
DROP TABLE assistant_rag_metadata;
DROP TABLE assistant_rag_embeddings;
DROP TABLE assistant_turns;
DROP INDEX idx_chat_updated;
DROP TABLE assistant_chats;
