-- +goose Up
ALTER TABLE assistant_rag_embeddings ADD COLUMN endpoint_hash TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE assistant_rag_embeddings DROP COLUMN endpoint_hash;
