-- +goose Up
CREATE TABLE assistant_rag_metadata (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    embedding_model TEXT NOT NULL,
    endpoint_hash TEXT NOT NULL,
    document_version INTEGER NOT NULL,
    dimensions INTEGER NOT NULL CHECK (dimensions > 0)
);

-- +goose Down
DROP TABLE assistant_rag_metadata;
