-- +goose Up
ALTER TABLE releases ADD COLUMN revision TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE releases DROP COLUMN revision;
