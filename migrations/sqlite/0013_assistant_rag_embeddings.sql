-- +goose Up
CREATE TABLE assistant_rag_embeddings (
    stack TEXT NOT NULL,
    service TEXT NOT NULL,
    embedding_model TEXT NOT NULL,
    document_version INTEGER NOT NULL,
    document_hash TEXT NOT NULL,
    dimensions INTEGER NOT NULL CHECK (dimensions > 0),
    embedding TEXT NOT NULL CHECK (json_valid(embedding)),
    updated_at TIMESTAMP NOT NULL CHECK (typeof(updated_at) = 'integer'),
    PRIMARY KEY (stack, service)
);

-- +goose Down
DROP TABLE assistant_rag_embeddings;
