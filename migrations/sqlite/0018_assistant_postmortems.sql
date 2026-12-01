-- +goose Up
CREATE TABLE assistant_postmortems (
    id TEXT NOT NULL PRIMARY KEY,
    source_chat_id TEXT NOT NULL UNIQUE REFERENCES assistant_chats(id),
    title TEXT NOT NULL,
    summary TEXT NOT NULL,
    impact TEXT NOT NULL,
    timeline_payload TEXT NOT NULL CHECK (json_valid(timeline_payload) AND json_type(timeline_payload) = 'array'),
    root_cause TEXT NOT NULL,
    resolution TEXT NOT NULL,
    corrective_actions_payload TEXT NOT NULL CHECK (json_valid(corrective_actions_payload) AND json_type(corrective_actions_payload) = 'array'),
    references_payload TEXT NOT NULL CHECK (json_valid(references_payload) AND json_type(references_payload) = 'object'),
    markdown TEXT NOT NULL,
    incident_started_at TIMESTAMP CHECK (incident_started_at IS NULL OR typeof(incident_started_at) = 'integer'),
    incident_ended_at TIMESTAMP CHECK (incident_ended_at IS NULL OR typeof(incident_ended_at) = 'integer'),
    created_at TIMESTAMP NOT NULL CHECK (typeof(created_at) = 'integer'),
    updated_at TIMESTAMP NOT NULL CHECK (typeof(updated_at) = 'integer')
);

CREATE INDEX idx_assistant_postmortems_time
    ON assistant_postmortems(incident_started_at DESC, created_at DESC, id);

CREATE TABLE assistant_postmortem_resources (
    postmortem_id TEXT NOT NULL REFERENCES assistant_postmortems(id) ON DELETE CASCADE,
    stack TEXT NOT NULL,
    service TEXT NOT NULL,
    PRIMARY KEY(postmortem_id, stack, service)
);

CREATE INDEX idx_assistant_postmortem_resources_stack_service
    ON assistant_postmortem_resources(stack, service, postmortem_id);

-- +goose Down
DROP TABLE assistant_postmortem_resources;
DROP TABLE assistant_postmortems;
