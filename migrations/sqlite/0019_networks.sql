-- +goose Up
-- id, name and stack live only in columns; payload holds the remaining observed network metadata.
CREATE TABLE networks (
    id TEXT NOT NULL PRIMARY KEY,
    name TEXT NOT NULL,
    stack TEXT,
    payload TEXT NOT NULL CHECK (json_valid(payload))
);
CREATE UNIQUE INDEX idx_networks_name ON networks(name);
CREATE INDEX idx_networks_stack ON networks(stack,name,id);

-- +goose Down
DROP INDEX idx_networks_stack;
DROP INDEX idx_networks_name;
DROP TABLE networks;
