-- +goose Up
ALTER TABLE assistant_turns
    ADD COLUMN created_at TIMESTAMP
        CHECK (created_at IS NULL OR typeof(created_at) = 'integer');

-- +goose Down
ALTER TABLE assistant_turns DROP COLUMN created_at;
