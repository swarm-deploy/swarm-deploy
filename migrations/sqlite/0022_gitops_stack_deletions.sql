-- +goose Up
CREATE TABLE gitops_stack_deletions (
    id TEXT NOT NULL PRIMARY KEY,
    stack TEXT NOT NULL UNIQUE,
    stack_id TEXT NOT NULL,
    source TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending','confirmed','failed')),
    revision TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    confirmed_at DATETIME,
    confirmed_by TEXT NOT NULL DEFAULT '',
    plan_payload TEXT NOT NULL,
    last_error TEXT NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE gitops_stack_deletions;
