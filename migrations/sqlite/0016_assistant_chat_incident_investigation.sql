-- +goose Up
ALTER TABLE assistant_chats
ADD COLUMN incident_investigation BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE assistant_chats DROP COLUMN incident_investigation;
