import type { ClusterJournalEvent, Deployment, DeploymentTimelineResponse } from "../api/types";

// Design fixture for the mock-only route. It deliberately shows a successful retry
// after a failed Init Job so the page cannot conflate an Attempt with its Deployment.
export const deployment: Deployment = {
  id: "demo-deployment-84f2",
  stack: "checklist",
  commit: "8c42e0a7d61f3b2a7c5e40d86a310b2f6d4e857a",
  status: "succeeded",
  phase: "completed",
  apply_status: "succeeded",
  verification_status: "succeeded",
  cleanup_status: "skipped",
  actual_state_status: "observed",
  comparison_basis: "successful_baseline",
  comparison_status: "known",
  started_at: "2026-12-09T10:04:13+03:00",
  finished_at: "2026-12-09T10:10:17+03:00",
  duration_ms: 364000,
  latest_attempt_id: "attempt-2",
  attempt_count: 2,
  summary: { added: 0, changed: 3, removed: 0, redacted: 0 },
  resources: { services: 2, configs: 0, secrets: 0, networks: 1, volumes: 0 },
  diff_available: true,
  services: [
    { name: "api", image: "example/checklist:v0.16.6", replicas: "2" },
    { name: "worker", image: "example/worker:v0.16.6", replicas: "1" },
  ],
  changes: [
    {
      resourceType: "service",
      resourceName: "api",
      field: "deploy.replicas",
      before: "1",
      after: "2",
      operation: "changed",
      redacted: false,
    },
    {
      resourceType: "service",
      resourceName: "api",
      field: "image",
      before: "example/checklist:v0.16.4",
      after: "example/checklist:v0.16.6",
      operation: "changed",
      redacted: false,
    },
    {
      resourceType: "service",
      resourceName: "worker",
      field: "image",
      before: "example/worker:v0.16.4",
      after: "example/worker:v0.16.6",
      operation: "changed",
      redacted: false,
    },
  ],
  attempts: [
    {
      id: "attempt-1",
      number: 1,
      status: "failed",
      phase: "apply",
      reason: "init_failed",
      diagnostic:
        "Init Job migrate-db: schema lock timeout. Application services were not applied.",
      apply_status: "skipped",
      verification_status: "skipped",
      cleanup_status: "skipped",
      actual_state_status: "unknown",
      started_at: "2026-12-09T10:04:13+03:00",
      finished_at: "2026-12-09T10:05:08+03:00",
      duration_ms: 55000,
      target_services: ["api", "worker"],
      skipped_services: [],
      planned_init_jobs: [{ ordinal: 1, service_name: "api", job_name: "migrate-db" }],
      init_jobs: [
        {
          ordinal: 1,
          job_name: "migrate-db",
          service_name: "api",
          status: "failed",
          started_at: "2026-12-09T10:04:13+03:00",
          finished_at: "2026-12-09T10:05:08+03:00",
          logs_available: true,
          logs_truncated: true,
        },
      ],
    },
    {
      id: "attempt-2",
      number: 2,
      status: "succeeded",
      phase: "completed",
      apply_status: "succeeded",
      verification_status: "succeeded",
      cleanup_status: "skipped",
      actual_state_status: "observed",
      started_at: "2026-12-09T10:08:02+03:00",
      finished_at: "2026-12-09T10:10:17+03:00",
      duration_ms: 135000,
      target_services: ["api", "worker"],
      skipped_services: [],
      planned_init_jobs: [{ ordinal: 1, service_name: "api", job_name: "migrate-db" }],
      init_jobs: [
        {
          ordinal: 1,
          job_name: "migrate-db",
          service_name: "api",
          status: "succeeded",
          started_at: "2026-12-09T10:08:02+03:00",
          finished_at: "2026-12-09T10:08:20+03:00",
          logs_available: true,
          logs_truncated: false,
        },
      ],
    },
  ],
  configuration_yaml:
    "services:\n  api:\n    image: example/checklist:v0.16.6\n    deploy:\n      replicas: 2\n  worker:\n    image: example/worker:v0.16.6\n",
};

// Separate coherent mock scenario: a deployment that succeeds on its first
// attempt. Reuse the successful execution's evidence, without the earlier retry.
const singleSuccessfulAttempt = {
  ...deployment.attempts[1],
  id: "attempt-single-1",
  number: 1,
};
export const singleAttemptDeployment: Deployment = {
  ...deployment,
  id: "demo-deployment-single",
  started_at: singleSuccessfulAttempt.started_at,
  finished_at: singleSuccessfulAttempt.finished_at,
  duration_ms: singleSuccessfulAttempt.duration_ms,
  latest_attempt_id: singleSuccessfulAttempt.id,
  attempt_count: 1,
  attempts: [singleSuccessfulAttempt],
};

export const commit = {
  author: "Артём",
  at: "2026-12-09T10:00:00+03:00",
  message: "Increase checklist replicas and update images",
};

export const initJobLogs: Record<string, string> = {
  "attempt-1":
    "10:04:15  migration 0243_add_index started\n10:04:40  waiting for schema lock\n10:05:08  ERROR: lock timeout; migration aborted",
  "attempt-2":
    "10:08:02  migration 0243_add_index started\n10:08:18  index created successfully\n10:08:20  migrations complete",
};
initJobLogs[singleSuccessfulAttempt.id] = initJobLogs["attempt-2"];

const eventBase = {
  producer_id: "agent-node-1",
  node_id: "node-1",
  sequence: 12,
  received_at: "2026-12-09T10:09:17+03:00",
  source: "docker_events",
  scope: "swarm",
  actor_id: "demo-actor",
  actor_name: "checklist_api",
  stack_name: "checklist",
  service_name: "checklist_api",
  task_id: "",
  task_name: "",
  container_id: "",
  image: "example/checklist:v0.16.6",
  attributes: {},
  severity: "info" as const,
  severity_reason: "",
  classifier: "node-journal",
};

export const journalEvents: ClusterJournalEvent[] = [
  {
    ...eventBase,
    id: "11111111-1111-4111-8111-111111111111",
    occurred_at: "2026-12-09T10:08:23+03:00",
    object_type: "service",
    action: "update",
    attributes: { replicas_old: "1", replicas_new: "2" },
  },
  {
    ...eventBase,
    id: "22222222-2222-4222-8222-222222222222",
    occurred_at: "2026-12-09T10:08:30+03:00",
    node_id: "worker-long-name",
    object_type: "task",
    action: "create",
    task_id: "task-c82a",
    task_name: "checklist_api.1",
  },
  {
    ...eventBase,
    id: "33333333-3333-4333-8333-333333333333",
    occurred_at: "2026-12-09T10:08:41+03:00",
    node_id: "worker-long-name",
    object_type: "task",
    action: "reject",
    task_id: "task-c82a",
    task_name: "checklist_api.1",
    severity: "error",
    severity_reason: "node draining",
  },
  {
    ...eventBase,
    id: "44444444-4444-4444-8444-444444444444",
    occurred_at: "2026-12-09T10:09:02+03:00",
    object_type: "task",
    action: "create",
    task_id: "task-b148",
    task_name: "checklist_api.1",
  },
  {
    ...eventBase,
    id: "55555555-5555-4555-8555-555555555555",
    occurred_at: "2026-12-09T10:09:14+03:00",
    object_type: "container",
    action: "start",
    task_id: "task-b148",
    task_name: "checklist_api.1",
    container_id: "container-1",
  },
];

// Shared by the design preview and mock HTTP routes for the real page.
export function refinedDeployment(base: Deployment): Deployment {
  return {
    ...base,
    attempts: base.attempts.map(attempt => attempt.status !== "succeeded" ? attempt : {
      ...attempt, init_jobs: [...attempt.init_jobs, {
        ordinal: 2, job_name: "check-schema", service_name: "api", status: "succeeded",
        started_at: "2026-12-09T10:08:20+03:00", finished_at: "2026-12-09T10:08:22+03:00",
        logs_available: false, logs_truncated: false,
      }],
    }),
  };
}

export function mockDeploymentTimeline(base: Deployment): DeploymentTimelineResponse {
  const attempt = base.attempts.find(item => item.id === base.latest_attempt_id) ?? base.attempts[0];
  return {
    events: [{
      id: `attempt:${attempt.id}:start`, occurred_at: attempt.started_at, kind: "attempt_started",
      severity: "info", title: "Deployment attempt started", attempt_id: attempt.id,
      attempt_number: attempt.number, target_services: base.services?.map(service => service.name) ?? [],
      skipped_services: [],
    }, {
      id: `attempt:${attempt.id}:stage:apply:finish`, occurred_at: "2026-12-09T10:09:20+03:00",
      kind: "stage_finished", severity: "info", title: "Deployment stage succeeded",
      attempt_id: attempt.id, stage: "apply", stage_status: "succeeded",
    }, {
      id: `attempt:${attempt.id}:stage:verification:start`, occurred_at: "2026-12-09T10:09:20+03:00",
      kind: "stage_started", severity: "info", title: "Deployment stage started",
      attempt_id: attempt.id, stage: "verification", stage_status: "running",
    }, {
      id: `attempt:${attempt.id}:stage:verification:finish`, occurred_at: "2026-12-09T10:10:02+03:00",
      kind: "stage_finished", severity: "info", title: "Deployment stage succeeded",
      attempt_id: attempt.id, stage: "verification", stage_status: "succeeded",
    }, ...journalEvents.map(event => ({
      id: "timeline:" + event.id, journal_event_id: event.id,
      journal_reason: event.severity_reason,
      occurred_at: event.occurred_at, severity: event.severity,
      kind: ({ "service update": "service_updated", "task create": "task_created", "task reject": "task_rejected", "container start": "container_started" } as Record<string, string>)[event.object_type + " " + event.action] ?? "runtime_error",
      title: [event.object_type, event.action].join(" "), runtime_action: event.action, object_type: event.object_type,
      attempt_id: base.latest_attempt_id, node_id: event.node_id,
      service_name: event.service_name, task_id: event.task_id, diagnostic_summary: event.severity_reason,
    }))],
    completeness: { commit_resolved: true, journal_available: true, journal_truncated: false,
      correlation_incomplete: false, omitted_events: 0, truncated: false },
  };
}
