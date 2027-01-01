-- +goose Up
ALTER TABLE services ADD COLUMN docker_id TEXT NOT NULL DEFAULT '';
UPDATE services
SET docker_id = COALESCE(json_extract(payload, '$.docker_id'), ''),
    payload = json_remove(payload, '$.docker_id')
WHERE json_type(payload, '$.docker_id') IS NOT NULL;
CREATE UNIQUE INDEX idx_services_docker_id ON services(docker_id) WHERE docker_id <> '';

-- +goose Down
DROP INDEX idx_services_docker_id;
UPDATE services SET payload = json_set(payload, '$.docker_id', docker_id) WHERE docker_id <> '';
ALTER TABLE services DROP COLUMN docker_id;
