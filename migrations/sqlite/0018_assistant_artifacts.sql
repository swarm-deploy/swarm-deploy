-- +goose Up
CREATE TABLE assistant_artifacts (
    id TEXT NOT NULL PRIMARY KEY,
    chat_id TEXT NOT NULL REFERENCES assistant_chats(id) ON DELETE CASCADE,
    turn_sequence INTEGER,
    type TEXT NOT NULL,
    logical_key TEXT,
    label TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    search_text TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    payload TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(payload) AND json_type(payload) = 'object'),
    occurred_at TIMESTAMP CHECK (occurred_at IS NULL OR typeof(occurred_at) = 'integer'),
    created_at TIMESTAMP CHECK (created_at IS NULL OR typeof(created_at) = 'integer'),
    updated_at TIMESTAMP CHECK (updated_at IS NULL OR typeof(updated_at) = 'integer'),
    UNIQUE(chat_id, type, logical_key)
);

CREATE INDEX idx_assistant_artifacts_type_time
    ON assistant_artifacts(type, occurred_at DESC, created_at DESC, id);

CREATE INDEX idx_assistant_artifacts_chat_turn
    ON assistant_artifacts(chat_id, turn_sequence, id);

CREATE TABLE assistant_artifact_resources (
    artifact_id TEXT NOT NULL REFERENCES assistant_artifacts(id) ON DELETE CASCADE,
    stack TEXT NOT NULL,
    service TEXT NOT NULL,
    PRIMARY KEY(artifact_id, stack, service)
);

CREATE INDEX idx_assistant_artifact_resources_stack_service
    ON assistant_artifact_resources(stack, service, artifact_id);

INSERT INTO assistant_artifacts (
    id,
    chat_id,
    turn_sequence,
    type,
    label,
    url,
    created_at,
    updated_at
)
SELECT
    lower(hex(randomblob(16))),
    turn.chat_id,
    turn.sequence,
    json_extract(artifact.value, '$.type'),
    json_extract(artifact.value, '$.label'),
    COALESCE(json_extract(artifact.value, '$.url'), ''),
    turn.created_at,
    turn.created_at
FROM assistant_turns AS turn,
     json_each(turn.payload, '$.artifacts') AS artifact
WHERE json_type(artifact.value) = 'object'
  AND json_type(artifact.value, '$.type') = 'text'
  AND json_type(artifact.value, '$.label') = 'text';

-- +goose Down
DROP TABLE assistant_artifact_resources;
DROP TABLE assistant_artifacts;
