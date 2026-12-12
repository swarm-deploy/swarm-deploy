-- +goose Up
ALTER TABLE services ADD COLUMN managed_by TEXT CHECK (managed_by IS NULL OR managed_by = 'gitops');
UPDATE services SET managed_by = 'gitops';

-- +goose Down
ALTER TABLE services DROP COLUMN managed_by;
