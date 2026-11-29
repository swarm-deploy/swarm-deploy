-- +goose Up
CREATE TABLE releases (
    id          TEXT PRIMARY KEY,
    stack_name  TEXT NOT NULL,
    service_name TEXT NOT NULL,
    source      TEXT NOT NULL,
    external_id TEXT NOT NULL,
    author      TEXT NOT NULL,
    body        TEXT NOT NULL,
    created_at  TIMESTAMP NOT NULL,
    updated_at  TIMESTAMP NOT NULL,
    UNIQUE (stack_name, service_name, source, external_id)
);

CREATE TABLE release_deployments (
    release_id    TEXT NOT NULL,
    deployment_id TEXT NOT NULL,
    linked_at     TIMESTAMP NOT NULL,
    PRIMARY KEY (release_id, deployment_id),
    FOREIGN KEY (release_id) REFERENCES releases(id) ON DELETE CASCADE
);

CREATE INDEX idx_releases_created ON releases(created_at DESC, id DESC);
CREATE INDEX idx_release_deployments_deployment ON release_deployments(deployment_id, release_id);

-- +goose Down
DROP INDEX idx_release_deployments_deployment;
DROP INDEX idx_releases_created;
DROP TABLE release_deployments;
DROP TABLE releases;
