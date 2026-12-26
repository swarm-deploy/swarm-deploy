import { serve } from "@hono/node-server";
import { createMockServer } from "@scalar/mock-server";
import { Hono } from "hono";
import { streamSSE } from "hono/streaming";
import { fileURLToPath } from "node:url";
import { cronSwarmServices, registerCronMocks } from "./mock-cron.mjs";

const hostname = "127.0.0.1";
const port = Number.parseInt(process.env.MOCK_API_PORT || "4010", 10);
const document = fileURLToPath(new URL("../../api/api-server.yaml", import.meta.url));

const openApiApp = await createMockServer({
  document,
  onRequest({ context }) {
    console.log(`[mock-api] ${context.req.method} ${context.req.path}`);
  },
});

const app = new Hono();

function deployment({ id, stack, commit, status, phase, startedAt, finishedAt, reason, services }) {
  const succeeded = status === "succeeded";
  const failed = status === "failed";
  const running = status === "running";

  return {
    id,
    stack,
    commit,
    status,
    phase,
    ...(reason ? { reason } : {}),
    apply_status: failed && phase === "apply" ? "failed" : succeeded || phase !== "apply" ? "succeeded" : "running",
    verification_status: failed && phase === "verification" ? "failed" : succeeded ? "succeeded" : running ? "pending" : "skipped",
    cleanup_status: succeeded ? "succeeded" : "skipped",
    actual_state_status: succeeded ? "observed" : "unknown",
    comparison_basis: succeeded ? "successful_baseline" : "last_attempt",
    comparison_status: succeeded ? "known" : "unknown",
    started_at: startedAt,
    ...(finishedAt ? { finished_at: finishedAt } : {}),
    summary: { added: 0, changed: services, removed: 0, redacted: 0 },
    resources: { services, configs: 1, secrets: 2, networks: 1, volumes: 0 },
    diff_available: true,
    latest_attempt_id: `${id}-attempt-1`,
    attempt_count: 1,
  };
}

function recentDeployments(stack) {
  return [
    deployment({
      id: `${stack}-deploy-104`, stack, commit: "893f4c2a1b7e", status: "succeeded", phase: "completed",
      startedAt: "2026-10-28T19:52:00Z", finishedAt: "2026-10-28T19:54:18Z", services: 3,
    }),
    deployment({
      id: `${stack}-deploy-103`, stack, commit: "893f4c2a1b7e", status: "running", phase: "apply",
      startedAt: "2026-10-28T19:49:00Z", services: 3,
    }),
    deployment({
      id: `${stack}-deploy-102`, stack, commit: "7a1be9d47c12", status: "succeeded", phase: "completed",
      startedAt: "2026-10-25T10:12:00Z", finishedAt: "2026-10-25T10:13:41Z", services: 1,
    }),
    deployment({
      id: `${stack}-deploy-101`, stack, commit: "5c3e2a72f8d4", status: "failed", phase: "verification",
      startedAt: "2026-10-25T09:44:00Z", finishedAt: "2026-10-25T09:45:03Z",
      reason: "Service web-api failed to start", services: 1,
    }),
  ];
}

function recentServiceDeployments(stack, service) {
  const image = `registry.example.test/${stack}/${service}`;
  const idPrefix = `${stack}-${service}-deploy`;

  return [
    {
      id: `${idPrefix}-204`,
      created_at: "2026-10-30T20:54:18Z",
      status: "succeeded",
      image: `${image}:2.14.3`,
      image_version: "2.14.3",
      image_digest: "sha256:4d5b55d59ea5452dc56d18819d4b87fb63239185112e983af094d8699362ef91",
      commit: "c8a421d947ef",
      application_revision: "8fa3b29c14b70f3cb50efdc5719ec12ce8c0952f",
    },
    {
      id: `${idPrefix}-203`,
      created_at: "2026-10-30T20:49:02Z",
      status: "running",
      image: `${image}:2.14.3`,
      image_version: "2.14.3",
      message: "Updating 2 of 3 service replicas",
    },
    {
      id: `${idPrefix}-202`,
      created_at: "2026-10-29T16:31:47Z",
      status: "failed",
      image: `${image}:2.14.2`,
      image_version: "2.14.2",
      message: `Service ${service} failed its health check during deployment`,
      commit: "f131e26a390b",
    },
    {
      id: `${idPrefix}-201`,
      created_at: "2026-10-28T09:12:33Z",
      status: "interrupted",
      image: `${image}:2.14.1`,
      image_version: "2.14.1",
      message: "Deployment was interrupted by a newer desired state",
      commit: "9bde028cb731",
    },
  ];
}

function deploymentActivity(interval) {
  const weekly = interval !== "daily";
  const count = weekly ? 8 : 30;
  const start = new Date(weekly ? "2026-09-07T00:00:00Z" : "2026-09-29T00:00:00Z");
  const step = (weekly ? 7 : 1) * 24 * 60 * 60 * 1000;
  return Array.from({ length: count }, (_, index) => ({
    start: new Date(start.getTime() + index * step).toISOString(),
    succeeded: index % (weekly ? 2 : 5) === 0 ? (weekly ? 3 + (index % 3) : 1) : 0,
    failed: index === count - 1 || index === Math.max(0, count - 4) ? 1 : 0,
    running: index === count - 1 ? 1 : 0,
    interrupted: index === Math.max(0, count - 3) ? 1 : 0,
    superseded: index === Math.max(0, count - 6) ? 1 : 0,
  }));
}

const swarmServices = [
  ...cronSwarmServices,
  {
    id: "svc-web-api-01", name: "web-api", full_name: "platform_web-api", stack: "platform",
    image: "registry.example.test/platform/web-api:v2.14.3", mode: "replicated",
    replicas: { running: 3, desired: 3 }, updated_at: "2026-10-28T20:54:18Z",
  },
  {
    id: "svc-worker-02", name: "events-worker", full_name: "platform_events-worker", stack: "platform",
    image: "registry.example.test/platform/events-worker:v4.8.0", mode: "replicated",
    replicas: { running: 1, desired: 3 }, updated_at: "2026-10-28T20:53:42Z",
  },
  {
    id: "svc-reports-03", name: "reports", full_name: "backoffice_reports", stack: "backoffice",
    image: "registry.example.test/backoffice/reports:2026.10.28", mode: "replicated",
    replicas: { running: 0, desired: 0 }, updated_at: "2026-10-28T18:12:09Z",
  },
  {
    id: "svc-agent-04", name: "node-metrics-agent", full_name: "monitoring_node-metrics-agent", stack: "monitoring",
    image: "registry.example.test/observability/node-metrics-agent:v1.22.1@sha256:6ee34dfdf8ac7248df53b94ed531f276b947211d20af27cc93bf97d9554a312f",
    mode: "global", replicas: { running: 4, desired: 4 }, updated_at: "2026-10-28T20:51:33Z",
  },
  {
    id: "svc-standalone-05", name: "debug-proxy", full_name: "debug-proxy", stack: "",
    image: "docker.io/library/nginx:1.27-alpine", mode: "replicated",
    replicas: { running: 1, desired: 1 }, updated_at: "2026-10-28T19:37:50Z",
  },
  {
    id: "svc-long-06", name: "customer-notification-delivery-reconciliation-worker", full_name: "messaging_customer-notification-delivery-reconciliation-worker", stack: "messaging",
    image: "registry.example.test/very-long-organization/customer-notification-delivery-reconciliation-worker:release-2026-10-28.1842",
    mode: "replicated", replicas: { running: 2, desired: 2 }, updated_at: "2026-10-28T20:50:04Z",
  },
];

const tasksByService = {
  "svc-web-api-01": [
    { id: "task-web-01-running-current", slot: 1, node: "node-manager-01", node_name: "manager-1", desired_state: "running", current_state: "running", container_id: "container-web-01", created_at: "2026-10-28T20:43:10Z", updated_at: "2026-10-28T20:43:17Z" },
    { id: "task-web-02-running-current", slot: 2, node: "node-worker-01", node_name: "worker-1", desired_state: "running", current_state: "running", container_id: "container-web-02", created_at: "2026-10-28T20:43:12Z", updated_at: "2026-10-28T20:43:19Z" },
    { id: "task-web-03-preparing-current", slot: 3, node: "node-worker-02", node_name: "worker-2", desired_state: "running", current_state: "preparing", container_id: "", created_at: "2026-10-28T20:53:12Z", updated_at: "2026-10-28T20:54:01Z" },
    { id: "task-web-03-failed-history", slot: 3, node: "node-worker-02", node_name: "worker-2", desired_state: "shutdown", current_state: "failed", container_id: "container-web-03-old", exit_code: 137, error: "task: non-zero exit (137): container was terminated", created_at: "2026-10-28T20:41:02Z", updated_at: "2026-10-28T20:52:48Z" },
  ],
  "svc-worker-02": [
    { id: "task-worker-01-running", slot: 1, node: "node-worker-01", node_name: "worker-1", desired_state: "running", current_state: "running", container_id: "container-worker-01", created_at: "2026-10-28T18:01:00Z", updated_at: "2026-10-28T20:52:00Z" },
    { id: "task-worker-02-failed", slot: 2, node: "node-worker-02", node_name: "worker-2", desired_state: "running", current_state: "failed", container_id: "container-worker-02", exit_code: 1, error: "connection refused while opening synthetic queue endpoint", created_at: "2026-10-28T20:40:00Z", updated_at: "2026-10-28T20:52:20Z" },
    { id: "task-worker-03-pending", slot: 3, node: "", desired_state: "running", current_state: "pending", container_id: "", created_at: "2026-10-28T20:52:30Z", updated_at: "2026-10-28T20:52:30Z" },
  ],
};

for (const service of swarmServices) {
  if (service.mode === "replicated") service.configured_replicas = service.replicas.desired;
  tasksByService[service.full_name] = tasksByService[service.id] || [];
}

function encoded(value) {
  return Buffer.from(value, "utf8").toString("base64");
}

function taskDetails(task) {
  const failed = task.current_state === "failed";
  return {
    id: task.id,
    service_id: task.id.includes("worker") ? "svc-worker-02" : "svc-web-api-01",
    node_id: task.node,
    slot: task.slot,
    desired_state: task.desired_state,
    current_state: task.current_state,
    ...(task.error ? { error: task.error } : {}),
    created_at: task.created_at,
    updated_at: task.updated_at,
    container_id: task.container_id,
    ...(task.exit_code !== undefined ? { exit_code: task.exit_code } : {}),
    image: task.id.includes("worker")
      ? "registry.example.test/platform/events-worker:v4.8.0"
      : "registry.example.test/platform/web-api:v2.14.3",
    environment: [
      { name: "APP_ENV", value: "production", encoded: false },
      { name: "LOG_LEVEL", value: "info", encoded: false },
      { name: "PORT", value: "8080", encoded: false },
      { name: "FEATURE_FLAGS", value: "audit=true=verbose", encoded: false },
      { name: "EMPTY_VALUE", value: "", encoded: false },
      { name: "WELCOME_MESSAGE", value: "Первая строка\nВторая строка", encoded: false },
      { name: "SERVICE_BASE_URL", value: "https://api.platform.example.test/v2/organizations/synthetic-organization/environments/production/services/realtime-task-details?include=health,deployments,alerts", encoded: false },
      { name: "CACHE_DIRECTORY", value: "/var/lib/swarm-deploy/runtime/cache/platform/web-api/releases/2026-10-28/assets/generated/metadata", encoded: false },
      { name: "DB_DSN", value: encoded("postgres://realtime_user:synthetic-password@db.example.test:5432/app?sslmode=require"), encoded: true },
      { name: "API_TOKEN", value: encoded("synthetic-realtime-token-not-valid"), encoded: true },
      { name: "UTF8_SECRET", value: encoded("Секрет=значение"), encoded: true },
      { name: "WEBHOOK_SIGNING_KEY", value: encoded("synthetic-webhook-signing-key-not-valid"), encoded: true },
      { name: "LONG_SETTING", value: "region=eu-west-1;features=events,alerts,reports;description=deterministic mock value for responsive layout verification", encoded: false },
      { name: "REQUEST_TIMEOUT", value: "30s", encoded: false },
    ],
    reservations: { nano_cpus: 250000000, memory_bytes: 134217728 },
    limits: { nano_cpus: 1000000000, memory_bytes: 536870912 },
    ...(failed ? { exit_code: task.exit_code ?? 1 } : {}),
  };
}

const allTasks = Object.values(tasksByService).flat();
const uniqueTasks = new Map(allTasks.map((task) => [task.id, task]));

const clusterJournalEventFixtures = [
  {
    id: "00000000-0000-4000-8000-000000000011", node_id: "node-worker-01", sequence: 1102,
    minutesAgo: 2, object_type: "container", action: "oom", actor_id: "container-debug",
    actor_name: "debug-proxy", container_id: "container-debug", exit_code: 137,
    attributes: { signal: "SIGKILL", memory_limit: "256MiB" }, severity: "critical", severity_reason: "container_oom",
  },
  {
    id: "00000000-0000-4000-8000-000000000001", node_id: "node-worker-02", sequence: 1100,
    minutesAgo: 4, object_type: "container", action: "oom", actor_id: "container-worker-02",
    actor_name: "platform_events-worker.2", stack_name: "platform", service_name: "platform_events-worker",
    task_id: "task-worker-02-failed", task_name: "platform_events-worker.2", container_id: "container-worker-02",
    image: "registry.example.test/platform/events-worker:v4.8.0", exit_code: 137,
    attributes: { signal: "SIGKILL", memory_limit: "512MiB" }, severity: "critical", severity_reason: "container_oom",
  },
  {
    id: "00000000-0000-4000-8000-000000000012", node_id: "node-worker-01", sequence: 1101,
    minutesAgo: 7, object_type: "container", action: "health_status", actor_id: "container-worker-01",
    actor_name: "platform_events-worker.1", stack_name: "platform", service_name: "platform_events-worker",
    task_id: "task-worker-01-running", task_name: "platform_events-worker.1", container_id: "container-worker-01",
    image: "registry.example.test/platform/events-worker:v4.8.0",
    attributes: { health_status: "unhealthy", failing_streak: "3" }, severity: "error", severity_reason: "container_unhealthy",
  },
  {
    id: "00000000-0000-4000-8000-000000000002", node_id: "node-worker-01", sequence: 1099,
    minutesAgo: 11, object_type: "container", action: "restart", actor_id: "container-web-02",
    actor_name: "platform_web-api.2", stack_name: "platform", service_name: "platform_web-api",
    task_id: "task-web-02-running-current", task_name: "platform_web-api.2", container_id: "container-web-02",
    image: "registry.example.test/platform/web-api:v2.14.3",
    attributes: { restart_count: "2" }, severity: "warning", severity_reason: "container_restarted",
  },
  {
    id: "00000000-0000-4000-8000-000000000003", node_id: "node-manager-01", sequence: 1098,
    minutesAgo: 18, object_type: "container", action: "start", actor_id: "container-web-01",
    actor_name: "platform_web-api.1", stack_name: "platform", service_name: "platform_web-api",
    task_id: "task-web-01-running-current", task_name: "platform_web-api.1", container_id: "container-web-01",
    image: "registry.example.test/platform/web-api:v2.14.3",
    attributes: { desired_state: "running" }, severity: "info", severity_reason: "container_lifecycle",
  },
  {
    id: "00000000-0000-4000-8000-000000000004", node_id: "node-worker-02", sequence: 1097,
    minutesAgo: 29, object_type: "container", action: "health_status", actor_id: "container-web-03-old",
    actor_name: "platform_web-api.3", stack_name: "platform", service_name: "platform_web-api",
    task_id: "task-web-03-failed-history", task_name: "platform_web-api.3", container_id: "container-web-03-old",
    image: "registry.example.test/platform/web-api:v2.14.2",
    attributes: { health_status: "unhealthy", failing_streak: "3" }, severity: "error", severity_reason: "container_unhealthy",
  },
  {
    id: "00000000-0000-4000-8000-000000000005", node_id: "node-worker-01", sequence: 1096,
    minutesAgo: 41, object_type: "container", action: "health_status", actor_id: "container-worker-01",
    actor_name: "platform_events-worker.1", stack_name: "platform", service_name: "platform_events-worker",
    task_id: "task-worker-01-running", task_name: "platform_events-worker.1", container_id: "container-worker-01",
    image: "registry.example.test/platform/events-worker:v4.8.0",
    attributes: { health_status: "healthy" }, severity: "info", severity_reason: "container_healthy",
  },
  {
    id: "00000000-0000-4000-8000-000000000006", node_id: "node-manager-01", sequence: 1095,
    minutesAgo: 58, object_type: "network", action: "connect", actor_id: "network-platform-overlay",
    actor_name: "platform-overlay", stack_name: "platform", service_name: "platform_web-api",
    attributes: { network_driver: "overlay", container: "container-web-01" }, severity: "info", severity_reason: "network_event",
  },
  {
    id: "00000000-0000-4000-8000-000000000007", node_id: "node-worker-02", sequence: 1094,
    minutesAgo: 76, object_type: "image", action: "pull", actor_id: "image-web-api-2143",
    actor_name: "registry.example.test/platform/web-api:v2.14.3", stack_name: "platform", service_name: "platform_web-api",
    image: "registry.example.test/platform/web-api:v2.14.3",
    attributes: { digest: "sha256:4f63d87d7b4b1f1cc934d95c1e797c569a9f704efb43f9e3a79c23a33c8c0f1a" },
    severity: "info", severity_reason: "unclassified_event",
  },
  {
    id: "00000000-0000-4000-8000-000000000008", node_id: "node-worker-01", sequence: 1093,
    minutesAgo: 103, object_type: "volume", action: "mount", actor_id: "volume-reports-data",
    actor_name: "reports-data", stack_name: "backoffice", service_name: "backoffice_reports",
    attributes: { mountpoint: "/var/lib/docker/volumes/reports-data/_data" }, severity: "info", severity_reason: "volume_event",
  },
  {
    id: "00000000-0000-4000-8000-000000000009", node_id: "node-manager-01", sequence: 1092,
    minutesAgo: 137, object_type: "daemon", action: "reload", actor_id: "docker-daemon",
    actor_name: "dockerd", attributes: { reason: "configuration reload" }, severity: "info", severity_reason: "daemon_reloaded",
  },
  {
    id: "00000000-0000-4000-8000-000000000010", node_id: "node-worker-02", sequence: 1091,
    minutesAgo: 181, source: "collector", object_type: "collector", action: "history_gap", actor_id: "node-journal-collector",
    actor_name: "node-journal", attributes: { expected_sequence: "1088", received_sequence: "1091" },
    severity: "warning", severity_reason: "event_history_gap",
  },
].map(({ minutesAgo, ...event }) => {
  const occurredAt = new Date(Date.now() - minutesAgo * 60_000).toISOString();
  return {
    producer_id: `node-journal-${event.node_id}`,
    occurred_at: occurredAt,
    received_at: new Date(Date.parse(occurredAt) + 1_000).toISOString(),
    source: "docker",
    scope: "swarm",
    actor_id: "",
    actor_name: "",
    stack_name: "",
    service_name: "",
    task_id: "",
    task_name: "",
    container_id: "",
    image: "",
    attributes: {},
    classifier: "mock-node-journal",
    ...event,
    raw: JSON.stringify({ fixture: "node-journal", sequence: event.sequence, action: event.action }),
  };
});

const clusterJournalSeverityRank = { info: 0, warning: 1, error: 2, critical: 3 };

function requestedValues(context, name) {
  return context.req.queries(name)?.map((value) => value.trim()).filter(Boolean) ?? [];
}

const mockSecrets = [
  {
    id: "secret-mock-database-password",
    name: "platform-database-password",
    description: "Database credential managed by the platform team",
    version_id: 7,
    created_at: "2026-10-27T16:20:00Z",
    external: { path: "production/platform/database/password", version_id: "42" },
    used_by: [{ stack: "platform", service: "web-api", target: "db_password" }],
  },
  {
    id: "secret-mock-signing-certificate",
    name: "edge-signing-certificate",
    description: "Synthetic certificate fixture",
    version_id: 3,
    created_at: "2026-10-25T11:45:00Z",
    used_by: [{ stack: "edge", service: "gateway", target: "signing_certificate" }],
  },
  {
    id: "secret-mock-worker-token",
    name: "events-worker-token",
    description: "External worker token",
    version_id: 11,
    created_at: "2026-10-23T09:10:00Z",
    external: { path: "production/workers/events/token", version_id: "8" },
    used_by: [{ stack: "platform", service: "events-worker", target: "worker_token" }],
  },
];

const mockSecretManagers = [
  {
    stack: "security-vault",
    service: "vault-cloud-secrets",
    kind: "cloud-secrets",
    controllable: true,
    available: true,
    version: "v0.5.2-pr18",
    provider: {
      name: "HashiCorp Vault",
      links: { doc: "https://developer.hashicorp.com/vault/docs" },
    },
    last_sync_at: "2026-10-29T21:45:00Z",
    next_sync_at: "2026-10-29T22:00:00Z",
  },
  {
    stack: "security-cloudru",
    service: "cloudru-cloud-secrets",
    kind: "cloud-secrets",
    controllable: true,
    available: true,
    version: "v0.5.2-pr18",
    provider: {
      name: "Cloud.ru Secret Manager",
      links: {
        doc: "https://cloud.ru/docs/scsm/ug/index",
        manager: "https://console.cloud.ru/spa/secret-manager/list?projectId=fictional-project",
      },
    },
    last_sync_at: "2026-10-29T21:40:00Z",
    next_sync_at: "2026-10-29T21:55:00Z",
  },
];

const failNextSecretManagerSync = new Set();

app.post("/api/v1/swarm/services/:serviceID/restart", (context) => {
  const service = swarmServices.find((item) => item.id === context.req.param("serviceID"));
  if (!service) return context.json({ error_message: "service not found" }, 404);
  if (service.mode === "replicated-job") return context.body(null, 204);
  if (service.mode !== "replicated") return context.json({ error_message: "only replicated services and replicated jobs can be restarted" }, 400);
  if (!service.configured_replicas) return context.json({ error_message: "cannot restart a service with zero configured replicas" }, 409);
  return context.body(null, 204);
});

app.put("/api/v1/swarm/services/:serviceID/replicas", async (context) => {
  const service = swarmServices.find((item) => item.id === context.req.param("serviceID"));
  if (!service) return context.json({ error_message: "service not found" }, 404);
  if (service.mode !== "replicated") return context.json({ error_message: "only replicated services can be scaled" }, 400);
  const { replicas } = await context.req.json();
  if (!Number.isSafeInteger(replicas) || replicas < 0) return context.json({ error_message: "invalid replicas" }, 400);
  service.configured_replicas = replicas;
  service.replicas.desired = replicas;
  service.updated_at = new Date().toISOString();
  return context.body(null, 204);
});

app.get("/api/v1/swarm/services", (context) => {
  const nodeIDs = context.req.queries("node_id") || [];
  const services = swarmServices.map((service) => ({ cron: false, ...service }));
  if (!nodeIDs.length) return context.json({ services });
  const selected = new Set(nodeIDs);
  return context.json({ services: services.filter((service) =>
    (tasksByService[service.id] || []).some((task) => selected.has(task.node))) });
});

// Synthetic database services for local DSN Builder verification; no real credentials.
app.get("/api/v1/secrets/suggestions/dsn", (context) => context.json({ suggestions: [
  { service_name: "infra_postgres", stack: "infra", engine: "postgresql", port: 5432 },
  { service_name: "infra_mysql", stack: "infra", engine: "mysql", port: 3306 },
  { service_name: "infra_custom_database", stack: "infra", engine: null, port: null },
] }));

app.get("/api/v1/secrets", (context) => context.json({ secrets: mockSecrets }));

app.post("/api/v1/secrets", async (context) => {
  const request = await context.req.json();
  if (request.name === "duplicate-secret") {
    return context.json({ error_message: "a Docker secret with this name already exists" }, 409);
  }
  if (request.name === "creation-error") {
    return context.json({ error_message: "unable to create Docker secret" }, 500);
  }
  return context.json({ id: `secret-created-${request.name}`, name: request.name });
});

app.get("/api/v1/secret-managers", (context) => context.json({ secret_managers: mockSecretManagers }));

app.post("/api/v1/secret-managers/:stack/:service/secrets", async (context) => {
  const request = await context.req.json();
  if (request.path === "duplicate/secret") {
    return context.json({ error_message: "secret already exists" }, 409);
  }
  if (request.path === "creation/error") {
    return context.json({ error_message: "external secret creation failed" }, 502);
  }
  const managerKey = `${context.req.param("stack")}/${context.req.param("service")}`;
  if (request.path === "sync/failure/demo") {
    failNextSecretManagerSync.add(managerKey);
  }
  const normalizedPath = String(request.path).trim().replace(/^\/+|\/+$/g, "");
  if (normalizedPath === "no-link/demo") {
    return context.json({ path: normalizedPath });
  }
  const isVault = context.req.param("service").includes("vault");
  const managerUrl = isVault
    ? `https://vault.example.test/ui/vault/secrets/kv/show/${normalizedPath.split("/").map(encodeURIComponent).join("/")}`
    : `https://console.cloud.ru/spa/secret-manager/secret?path=${encodeURIComponent(normalizedPath)}`;
  return context.json({ path: normalizedPath, manager_url: managerUrl });
});

app.post("/api/v1/secret-managers/:stack/:service/sync", (context) => {
  const managerKey = `${context.req.param("stack")}/${context.req.param("service")}`;
  if (failNextSecretManagerSync.delete(managerKey)) {
    return context.json({ error_message: "synchronization failed in deterministic mock scenario" }, 503);
  }
  const createdPath = context.req.query("created_path");
  const createdKey = context.req.query("created_key");
  const logicalPath = [createdPath, createdKey].filter(Boolean).join("/");
  const secret = createdPath && createdPath !== "unresolved/demo"
    ? {
        id: `mock-swarm-secret-${logicalPath}`,
        name: `synced-${logicalPath.replaceAll("/", "-")}`,
      }
    : undefined;
  return context.json({
    created: 1,
    updated: 0,
    removed: 0,
    unchanged: 2,
    ...(secret ? { secret } : {}),
  });
});

app.get("/api/v1/swarm/services/:service/tasks", (context) => {
  const tasks = tasksByService[context.req.param("service")] || [];
  return context.json({ tasks });
});

app.get("/api/v1/swarm/tasks/:task", (context) => {
  const task = uniqueTasks.get(context.req.param("task"));
  if (!task) return context.json({ error_message: "Task not found" }, 404);
  context.header("Cache-Control", "no-store");
  return context.json(taskDetails(task));
});

const taskLogMessages = [
  ["INFO", "service request completed", { status: 200 }],
  ["WARN", "synthetic retry scheduled", { attempt: 2 }],
  ["INFO", "worker heartbeat", { node: "worker-1" }],
  ["DEBUG", "cache key checked", { cache_hit: false }],
  ["INFO", "request accepted", { status: 202 }],
  ["INFO", "upstream connection established", { upstream: "worker" }],
  ["ERROR", "upstream request timed out", { status: 504 }],
  ["WARN", "request latency exceeded threshold", { duration_ms: 850 }],
  ["INFO", "retry completed", { attempt: 2 }],
  ["INFO", "background job completed", { queue: "default" }],
];

const taskLogEntries = Array.from({ length: 20 }, (_, index) => {
  const [level, message, fields] = taskLogMessages[index % taskLogMessages.length];
  const timestamp = new Date(Date.parse("2026-10-28T20:50:00Z") + index * 12_000).toISOString();
  const attributes = {
    request_id: `mock-${String(index + 1).padStart(3, "0")}`,
    "trace-id": (index + 1).toString(16).padStart(32, "0"),
    ...fields,
  };
  const stream = level === "WARN" || level === "ERROR" ? "stderr" : "stdout";
  const raw_message = JSON.stringify({ time: timestamp, level, msg: message, ...attributes });
  return { timestamp, stream, level, message, attributes, raw_message };
});

app.get("/api/v1/config", (context) => context.json({
  web: { ui: { cronEnabled: true, logViewer: { linkFields: { "trace-id": "http://tracer.example/{value}" } } } },
}));

app.get("/api/tasks/:task/logs", (context) => streamSSE(context, async (stream) => {
  const parse = context.req.query("parse") === "true";
  const levels = new URL(context.req.url).searchParams.getAll("levels");
  if (parse) {
    const counts = {};
    for (const { level } of taskLogEntries) counts[level] = (counts[level] ?? 0) + 1;
    await stream.writeSSE({ event: "counts", data: JSON.stringify({ counts }) });
  }
  for (const entry of taskLogEntries) {
    if (parse && levels.length > 0 && !levels.includes(entry.level)) continue;
    const payload = parse ? entry : { timestamp: entry.timestamp, stream: entry.stream, message: entry.raw_message };
    await stream.writeSSE({ event: "log", data: JSON.stringify(payload) });
  }
  await stream.writeSSE({ event: "eof", data: "{}" });
}));

// Stack-scoped alerts keep the Stack Details preview deterministic. `storefront` has no alerts.
const stackAlerts = [
  {
    id: "payments-sync-failed", fingerprint: "sync_failed:payments", kind: "sync_failed",
    resourceType: "stack", resourceId: "payments", status: "open",
    title: "Stack synchronization failed",
    message: "Service payments-worker failed its health check during deployment",
    failureStage: "verification", errorCode: "service_failed",
    occurrences: 2, openedAt: "2026-10-28T19:44:00Z", updatedAt: "2026-10-28T19:45:03Z",
    openEventId: "payments-sync-failed-open", latestEventId: "payments-sync-failed-latest",
  },
  {
    id: "sandbox-sync-failed", fingerprint: "sync_failed:sandbox", kind: "sync_failed",
    resourceType: "stack", resourceId: "sandbox", status: "open",
    title: "Stack synchronization failed because the API container exited before passing its health check",
    message: "The API container exited with code 1",
    failureStage: "apply", errorCode: "apply_failed",
    occurrences: 1, openedAt: "2026-10-28T19:40:00Z", updatedAt: "2026-10-28T19:40:00Z",
    openEventId: "sandbox-sync-failed-open", latestEventId: "sandbox-sync-failed-open",
  },
];

app.get("/api/v1/alerts", (context) => {
  const stack = context.req.query("stack");
  const status = context.req.query("status");
  const limit = Number.parseInt(context.req.query("limit") || "100", 10);
  const alerts = stackAlerts.filter((alert) => (!stack || alert.resourceId === stack)
    && (!status || alert.status === status));
  return context.json({ alerts: alerts.slice(0, Number.isFinite(limit) ? Math.max(0, limit) : 100) });
});

app.get("/api/v1/alerts/:id", (context) => {
  const alert = stackAlerts.find((item) => item.id === context.req.param("id"));
  return alert ? context.json(alert) : context.json({ error_message: "Alert not found" }, 404);
});

app.get("/api/v1/deployments/filters", (context) => {
  console.log(`[mock-api] GET ${context.req.path} (deployment filter fixtures)`);
  return context.json({
    stacks: ["web", "worker", "infra"],
    services: [
      { stack_name: "web", service_name: "api" },
      { stack_name: "web", service_name: "frontend" },
      { stack_name: "worker", service_name: "queue" },
      { stack_name: "infra", service_name: "proxy" },
    ],
  });
});

app.get("/api/v1/deployments", (context) => {
  const stacks = context.req.queries("stack")?.map((stack) => stack.trim()).filter(Boolean) ?? [];
  const services = context.req.queries("service_name")?.map((service) => service.trim()).filter(Boolean) ?? [];
  const stackServices = { web: ["api", "frontend"], worker: ["queue"], infra: ["proxy"] };
  const candidateStacks = stacks.length > 0 ? stacks : services.length > 0 ? Object.keys(stackServices) : ["web"];
  const selectedStacks = candidateStacks.filter((stack) => (
    services.length === 0 || services.some((service) => stackServices[stack]?.includes(service))
  ));
  const limit = Number.parseInt(context.req.query("limit") || "4", 10);
  const deployments = selectedStacks.flatMap(recentDeployments)
    .slice(0, Number.isFinite(limit) ? Math.max(0, limit) : 4);
  console.log(`[mock-api] GET ${context.req.path} (recent deployment fixtures)`);
  return context.json({ deployments });
});

app.get("/api/v1/stacks/:stack/services/:service/deployments", (context) => {
  const stack = context.req.param("stack");
  const service = context.req.param("service");
  const requestedLimit = Number.parseInt(context.req.query("limit") || "5", 10);
  const limit = Number.isFinite(requestedLimit) ? Math.min(100, Math.max(1, requestedLimit)) : 5;
  const deployments = recentServiceDeployments(stack, service).slice(0, limit);
  console.log(`[mock-api] GET ${context.req.path} (service deployment fixtures)`);
  return context.json({ deployments });
});

app.get("/api/v1/stacks/:stack/deployments/activity", (context) => {
  const interval = context.req.query("interval") === "daily" ? "daily" : "weekly";
  console.log(`[mock-api] GET ${context.req.path} (${interval} activity fixtures)`);
  return context.json({ buckets: deploymentActivity(interval) });
});

// Deterministic optional Node Journal metrics for UI development.
const metricsEnabled = process.env.MOCK_JOURNAL_DISABLED !== "1";
app.get("/api/v1/cluster", (context) => context.json({ journal_enabled: metricsEnabled }));

const metricsNodes = [
  { id: "node-manager-01", hostname: "manager-1", manager_status: "leader", addr: "192.0.2.10" },
  { id: "node-worker-01", hostname: "worker-1", manager_status: "worker", addr: "192.0.2.11" },
  { id: "node-worker-02", hostname: "worker-2", manager_status: "worker", addr: "192.0.2.12" },
];
const mockNodes = metricsNodes.map((node) => ({
  ...node, status: "ready", availability: "active", engine_version: "28.3.3",
  platform_os: "linux", platform_architecture: "x86_64",
  cpu_nano: 4e9, memory_bytes: 8 * 1024 ** 3, labels: { region: "eu" },
}));
app.get("/api/v1/nodes", (context) => context.json({ nodes: mockNodes }));
app.get("/api/v1/nodes/:nodeId", (context) => {
  const node = mockNodes.find((item) => item.id === context.req.param("nodeId"));
  return node ? context.json(node) : context.json({ error_message: "Node not found" }, 404);
});

const validResourceWindow = (window) => ["1h", "24h", "7d"].includes(window);
const resourceWindowMs = { "1h": 3600000, "24h": 86400000, "7d": 604800000 };
const mockHeadroom = (index) => ({ total_cpu: 4, free_cpu: 0.8 + index, total_mem_mb: 8192, free_mem_mb: 1024 + 512 * index });
const mockMetadata = (nodeId, kind, name, id, taskId = "", slot = 0) => ({
  node_id: nodeId, container_id: id, kind, workload_name: name, task_id: taskId, slot,
});

app.get("/api/v1/swarm/services/:service/resource-profile", (context) => {
  if (!metricsEnabled) return context.json({ error_message: "node journal is not configured" }, 404);
  const window = context.req.query("window") || "24h";
  if (!validResourceWindow(window)) return context.json({ error_message: "invalid resource window" }, 400);
  const name = context.req.param("service");
  const service = swarmServices.find((item) => item.full_name === name);
  const observed = service?.replicas.running > 0;
  const scale = window === "1h" ? 0.7 : window === "7d" ? 1.12 : 1;
  const problematic = name === "platform_events-worker";
  const nodes = metricsNodes.map((node, index) => ({ node_id: node.id, collected_at: new Date().toISOString(), headroom: mockHeadroom(index) }));
  return context.json({
    service_name: name,
    configured: { cpu_limit: 1, cpu_reservation: 0.25, mem_limit_mb: 512, mem_reservation_mb: 128, replicas: service?.replicas.desired ?? 0, mode: service?.mode ?? "replicated" },
    usage: { cpu_avg: observed ? 0.24 * scale : 0, cpu_p95: observed ? 0.62 * scale : 0, cpu_max: observed ? 0.91 * scale : 0,
      cpu_throttled_ratio: observed ? (problematic ? 0.21 : 0.03) : 0, mem_avg_mb: observed ? 185 * scale : 0,
      mem_p95_mb: observed ? 310 * scale : 0, mem_max_mb: observed ? (problematic ? 498 : 370) * scale : 0 },
    signals: { oom_kills_total: observed && problematic ? 2 : 0, mem_trend: observed ? (problematic ? "MONOTONIC_GROWTH" : "STABLE") : "INSUFFICIENT_DATA",
      mem_skew_ratio: problematic ? 2.4 : 1.2, cpu_skew_ratio: 1.1,
      leaking_containers: observed && problematic ? [{ container_id: "container-worker-01", task_id: "task-worker-01-running", node_id: "node-worker-01", slope_mb_per_hour: 17.3, r_squared: 0.96 }] : [] },
    observed_containers: observed ? service.replicas.running : 0, active_tasks_max: observed ? service.replicas.running : 0,
    ...(observed ? { container_detail_from: new Date(Date.now() - resourceWindowMs[window]).toISOString(), container_detail_through: new Date().toISOString() } : {}),
    nodes_headroom: nodes,
    placement_headroom: { eligible_nodes_count: nodes.length, min_free_mem_mb: 1024, max_free_mem_mb: 2048, min_free_cpu: 0.8, max_free_cpu: 2.8 },
  });
});

app.get("/api/v1/swarm/tasks/:taskId/resource-timeline", (context) => {
  if (!metricsEnabled) return context.json({ error_message: "node journal is not configured" }, 404);
  const window = context.req.query("window") || "24h";
  if (!validResourceWindow(window)) return context.json({ error_message: "invalid resource window" }, 400);
  const taskId = context.req.param("taskId");
  const task = Object.values(tasksByService).flat().find((item) => item.id === taskId && item.container_id);
  if (!task) return context.json({ error_message: "resource observations not found" }, 404);
  const count = resourceWindowMs[window] / 300000;
  return context.json({
    container: mockMetadata(task.node, "swarm_task", task.id.includes("worker") ? "platform_events-worker" : "platform_web-api", task.container_id, task.id, task.slot),
    points: Array.from({ length: count }, (_, i) => ({
      bucket_ts: new Date(Date.now() - (count - i) * 300000).toISOString(),
      cpu_avg: 0.3 + (i % 5) / 10, cpu_max: 0.85, cpu_throttled_ratio: 0.08,
      mem_avg_mb: 160 + i / count * 200, mem_max_mb: 200 + i / count * 200,
      oom_kills: task.exit_code === 137 && i === count - 1 ? 1 : 0,
    })),
  });
});

app.get("/api/v1/nodes/:nodeId/top-consumers", (context) => {
  if (!metricsEnabled) return context.json({ error_message: "node journal is not configured" }, 404);
  const nodeId = context.req.param("nodeId");
  const window = context.req.query("window") || "1h";
  const sortBy = context.req.query("sortBy") || "mem_max";
  const limit = Number(context.req.query("limit") || "10");
  if (!validResourceWindow(window) || !["mem_max", "cpu_max", "oom_kills"].includes(sortBy) || !Number.isInteger(limit) || limit < 1 || limit > 1000) {
    return context.json({ error_message: "invalid consumer query" }, 400);
  }
  const index = metricsNodes.findIndex((node) => node.id === nodeId);
  if (index < 0) return context.json({ containers: [] });
  const consumers = [
    { container: mockMetadata(nodeId, "swarm_task", "platform_web-api", "container-api", "task-web-01-running-current", 1), cpu_max: 0.82, mem_max_mb: 396, oom_kills: 0 },
    { container: mockMetadata(nodeId, "compose", "monitoring_prometheus", "container-prometheus"), cpu_max: 1.4, mem_max_mb: 1450, oom_kills: 0 },
    { container: mockMetadata(nodeId, "standalone", "debug-proxy", "container-debug"), cpu_max: 0.38, mem_max_mb: 242, oom_kills: 2 },
  ];
  const sortKey = sortBy === "mem_max" ? "mem_max_mb" : sortBy;
  consumers.sort((left, right) => right[sortKey] - left[sortKey]);
  return context.json({ headroom: mockHeadroom(index), containers: consumers.slice(0, limit) });
});

app.get("/api/v1/cluster/events", (context) => {
  if (!metricsEnabled) return context.json({ error_message: "node journal is not configured" }, 404);
  const from = Date.parse(context.req.query("from") || "");
  if (!Number.isFinite(from)) return context.json({ error_message: "invalid from timestamp" }, 400);

  const nodeIDs = requestedValues(context, "node_id");
  const stackNames = requestedValues(context, "stack_name");
  const serviceNames = requestedValues(context, "service_name");
  const taskIDs = requestedValues(context, "task_id");
  const objectTypes = requestedValues(context, "object_type");
  const minimumSeverity = context.req.query("minimum_severity") || "info";
  const minimumSeverityRank = clusterJournalSeverityRank[minimumSeverity];
  if (minimumSeverityRank === undefined) return context.json({ error_message: "invalid minimum severity" }, 400);

  const requestedLimit = Number.parseInt(context.req.query("limit") || "100", 10);
  const limit = Number.isFinite(requestedLimit) ? Math.min(1000, Math.max(1, requestedLimit)) : 100;
  const events = clusterJournalEventFixtures.filter((event) => (
    Date.parse(event.occurred_at) >= from
    && (nodeIDs.length === 0 || nodeIDs.includes(event.node_id))
    && (stackNames.length === 0 || stackNames.includes(event.stack_name))
    && (serviceNames.length === 0 || serviceNames.includes(event.service_name))
    && (taskIDs.length === 0 || taskIDs.includes(event.task_id))
    && (objectTypes.length === 0 || objectTypes.includes(event.object_type))
    && clusterJournalSeverityRank[event.severity] >= minimumSeverityRank
  )).slice(0, limit);

  console.log(`[mock-api] GET ${context.req.path} (${events.length} node journal fixtures)`);
  return context.json({ events });
});

app.get("/api/v1/cluster/events/:id", (context) => {
  if (!metricsEnabled) return context.json({ error_message: "node journal is not configured" }, 404);
  const event = clusterJournalEventFixtures.find((item) => item.id === context.req.param("id"));
  return event ? context.json(event) : context.json({ error_message: "Node Journal event not found" }, 404);
});

const mockPostmortems = [
  {
    id: "healthy-service", source_chat_id: "mock-healthy-chat", title: "web-gateway-http работает корректно",
    summary: "При запросе состояния сервиса web-gateway-http выявлено, что сервис находится в состоянии healthy, запущена одна реплика из одной ожидаемой, последнее развёртывание завершилось успешно. Проблем и предупреждений не обнаружено.",
    resources: [{ stack: "web", service: "web-gateway-http" }], impact: "", root_cause: "", resolution: "",
    timeline: [], corrective_actions: [], references: { alert_ids: [], deployment_ids: [] },
    created_at: "2026-12-05T13:01:17Z", updated_at: "2026-12-05T13:01:17Z",
    markdown: "# web-gateway-http работает корректно\n\nСервис healthy, проблем не обнаружено.\n",
  },
  {
    id: "payment-incident", source_chat_id: "mock-incident-chat", title: "Недоступность payment-api",
    summary: "После развёртывания новой версии сервис перестал обрабатывать запросы из-за ошибки подключения к БД.",
    resources: [{ stack: "production", service: "payment-api" }, { stack: "production", service: "postgres" }],
    impact: "Ошибки HTTP 502 при проведении платежей.",
    root_cause: "Некорректное значение `DATABASE_URL` после обновления конфигурации.",
    resolution: "Выполнен откат к предыдущей версии.",
    incident_started_at: "2026-12-05T11:32:00Z", incident_ended_at: "2026-12-05T11:47:00Z",
    timeline: [
      { at: "2026-12-05T11:32:00Z", description: "Начало развёртывания", assumption: false },
      { at: "2026-12-05T11:34:00Z", description: "Обнаружена недоступность сервиса", assumption: true },
      { at: "2026-12-05T11:41:00Z", description: "Запущен откат", assumption: false },
      { at: "2026-12-05T11:47:00Z", description: "Работа восстановлена", assumption: false },
    ],
    corrective_actions: [
      { description: "Проверка конфигурации перед деплоем", status: "planned", owner: "Алексей", due_at: "2026-12-09T15:00:00Z" },
      { description: "Обновление документации", status: "completed" },
    ],
    references: { alert_ids: ["a1-23"], deployment_ids: ["e1-23", "e1-24"] },
    created_at: "2026-12-05T13:01:17Z", updated_at: "2026-12-05T15:03:00Z",
    markdown: "# Недоступность payment-api\n\nПосле развёртывания сервис перестал обрабатывать запросы из-за ошибки подключения к БД.\n\n## Влияние\n\nОшибки HTTP 502 при проведении платежей.\n\n## Корневая причина\n\nНекорректное значение `DATABASE_URL` после обновления конфигурации.\n\n## Устранение\n\nВыполнен откат к предыдущей версии.\n\n## Хронология\n\n- 14:32 Начало развёртывания\n- 14:34 Обнаружена недоступность сервиса (предположение)\n- 14:41 Запущен откат\n- 14:47 Работа восстановлена\n\n## Корректирующие действия\n\n- Запланировано: проверка конфигурации перед деплоем, ответственный Алексей, срок 09.12.2026\n- Выполнено: обновление документации\n\n## Связанные объекты\n\n- Алерт a1-23\n- Развёртывания e1-23, e1-24\n",
  },
];

const assistantActivity = [
  { id: "1", tool: "incident_context_get", title: "Получение контекста инцидента", arguments: {}, status: "completed", duration_ms: 2 },
  { id: "2", tool: "git_repository_diagnostics", title: "Диагностика Git-репозитория", arguments: {}, status: "completed", duration_ms: 431 },
  { id: "4", tool: "alert_list", title: "Поиск алертов", arguments: { status: "open", limit: 10 }, status: "completed", duration_ms: 2 },
  { id: "5", tool: "deployment_list", title: "Получение списка деплоев", arguments: {}, status: "completed", duration_ms: 4 },
  { id: "6", tool: "alert_list", title: "Поиск алертов", arguments: { status: "resolved", limit: 10 }, status: "completed", duration_ms: 1 },
];
const activeAssistantChatID = "mock-assistant-activity-active";
const savedAssistantChatID = "mock-assistant-activity-completed";
const assistantRequestID = "mock-assistant-activity-request";
const assistantQuestion = { role: "user", sequence: 0, content: "Проверь инцидент и последние деплои." };
let assistantActivityCancelled = false;

function assistantActivitySnapshot(status) {
  const { duration_ms: _, ...last } = assistantActivity.at(-1);
  return [...assistantActivity.slice(0, -1), { ...last, status }];
}

app.get("/api/v1/assistant/chats/:id", (context, next) => {
  const id = context.req.param("id");
  if (id !== activeAssistantChatID && id !== savedAssistantChatID) return next();
  const active = id === activeAssistantChatID && !assistantActivityCancelled;
  const messages = [assistantQuestion];
  if (id === savedAssistantChatID) {
    messages.push({
      role: "assistant", sequence: 1,
      content: "Проверил состояние репозитория, алерты и последние деплои.",
      activity: assistantActivity,
    });
  }
  return context.json({
    id, title: "Проверка инцидента", unread: false, read_only: false, incident_investigation: true,
    created_at: "2026-12-24T11:32:00Z", updated_at: "2026-12-24T11:32:02Z",
    messages,
    ...(active && { active_request: {
      request_id: assistantRequestID, cancellable: true, activity: assistantActivitySnapshot("in_progress"),
    } }),
  });
});

app.post("/api/v1/assistant/chat", async (context, next) => {
  const request = await context.req.json();
  if (request.request_id !== assistantRequestID) return next();
  return context.json({
    conversation_id: activeAssistantChatID, request_id: assistantRequestID,
    status: assistantActivityCancelled ? "cancelled" : "in_progress",
    cancellable: !assistantActivityCancelled,
    activity: assistantActivitySnapshot(assistantActivityCancelled ? "cancelled" : "in_progress"),
  });
});

app.post("/api/v1/assistant/chats/:id/cancel", (context, next) => {
  if (context.req.param("id") !== activeAssistantChatID) return next();
  assistantActivityCancelled = true;
  return context.body(null, 204);
});

app.get("/api/v1/assistant/artifacts", (context) => context.json({
  artifacts: mockPostmortems.map((item) => ({
    id: item.id, type: "postmortem", label: item.title, summary: item.summary, url: "",
    source_chat_id: item.source_chat_id, source_chat_title: item.title,
    created_at: item.created_at, updated_at: item.updated_at,
  })),
}));

app.get("/api/v1/assistant/postmortems/:id", (context) => {
  const item = mockPostmortems.find((report) => report.id === context.req.param("id"));
  return item ? context.json(item) : context.json({ message: "Postmortem not found" }, 404);
});

app.get("/api/v1/assistant/usage", (context) => {
  const { from, to, interval } = context.req.query();
  const dayMs = 86_400_000;
  const dateOnly = /^\d{4}-\d{2}-\d{2}$/;
  const start = Date.parse(from);
  const end = Date.parse(to);
  if (!dateOnly.test(from) || !dateOnly.test(to) || !(end > start) ||
      !["daily", "weekly", "monthly"].includes(interval)) {
    return context.json({ error_message: "Invalid usage range or interval" }, 400);
  }

  const today = Date.parse(new Date().toISOString().slice(0, 10));
  const buckets = new Map();
  for (let time = Math.max(start, today - 399 * dayMs); time < Math.min(end, today + dayMs); time += dayMs) {
    const bucketDate = new Date(time);
    const daysAgo = (today - time) / dayMs;
    const weekday = bucketDate.getUTCDay();
    const input = (weekday === 0 || weekday === 6 ? 12_000 : 46_000) + (daysAgo * 19_813) % 75_000;
    const output = Math.round(input * (0.12 + (daysAgo % 5) * 0.025));

    if (interval === "weekly") bucketDate.setUTCDate(bucketDate.getUTCDate() - (weekday + 6) % 7);
    if (interval === "monthly") bucketDate.setUTCDate(1);
    const key = bucketDate.toISOString().slice(0, 10);
    const bucket = buckets.get(key) ?? { start: key, input_tokens: 0, output_tokens: 0, total_tokens: 0 };
    bucket.input_tokens += input;
    bucket.output_tokens += output;
    bucket.total_tokens += input + output;
    buckets.set(key, bucket);
  }
  return context.json({ buckets: [...buckets.values()] });
});

registerCronMocks(app);
app.route("/", openApiApp);

serve(
  {
    fetch: app.fetch,
    hostname,
    port,
  },
  () => {
    console.log(`[mock-api] OpenAPI mock server is listening on http://${hostname}:${port}`);
  },
);
