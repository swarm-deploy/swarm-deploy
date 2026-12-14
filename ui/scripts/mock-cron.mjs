// In-memory Cron Controller fixtures for the mock UI.
const definitions = [
  { id: "backup", name: "ops_backup", stack: "ops", image: "example.test/backup:v2" },
  { id: "cleanup", name: "ops_cleanup", stack: "ops", image: "example.test/cleanup:v1" },
];

export const cronSwarmServices = definitions.map((job) => ({
  id: `service-${job.id}`,
  name: job.name.slice(job.stack.length + 1),
  full_name: job.name,
  stack: job.stack,
  image: job.image,
  mode: "replicated",
  cron: true,
  configured_replicas: 0,
  replicas: { running: 0, desired: 0 },
  updated_at: new Date().toISOString(),
}));

export function registerCronMocks(app) {
  const time = (minutes) => new Date(Date.now() + minutes * 60_000).toISOString();
  const makeRun = (job, id, minutes, source = "scheduler") => ({
    job,
    run_id: id,
    trigger_source: source,
    actor: source === "manual" ? "admin" : "",
    status: "succeeded",
    reason: "",
    created_at: time(minutes),
    started_at: time(minutes + 1),
    finished_at: time(minutes + 2),
  });
  const runs = [
    makeRun(definitions[0], "run-1042", -30),
    makeRun(definitions[0], "run-1039", -90, "manual"),
    makeRun(definitions[1], "run-1040", -300),
  ];
  const acceptedStarts = new Map();
  let nextRun = 1042;
  const notFound = (c) => c.json({ error_code: "not_found", error_message: "Cron resource not found" }, 404);

  function artifactsFor(run) {
    return Array.from({ length: run.run_id === "run-1042" ? 7 : 1 }, (_, index) => ({
      artifact_id: `artifact-${run.run_id}-${index + 1}`,
      observed_at: run.finished_at,
      fields: { result: "ok", count: String(42 + index) },
    }));
  }

  app.get("/api/v1/cron/runs", (c) => {
    const { service_name, stack_name } = c.req.query();
    if (!service_name?.trim()) {
      return c.json({ error_code: "invalid_argument", error_message: "service_name is required" }, 400);
    }
    const selected = runs.filter(({ job }) => job.name === service_name && (!stack_name || job.stack === stack_name));
    const summaries = selected.map(({ job: _job, ...run }) => {
      const artifacts = artifactsFor(run);
      return {
        ...run,
        artifacts: artifacts.slice(0, 5),
        artifacts_next_cursor: artifacts.length > 5 ? `${run.run_id}:5` : "",
      };
    });
    return c.json({ runs: summaries, next_cursor: "", schedule_gaps: [], last_reconcile_at: time(-1) });
  });

  app.get("/api/v1/cron/runs/:id/artifacts", (c) => {
    const run = runs.find((item) => item.run_id === c.req.param("id"));
    if (!run) return notFound(c);
    const cursor = c.req.query("cursor");
    if (cursor && cursor !== `${run.run_id}:5`) {
      return c.json({ error_code: "invalid_argument", error_message: "Invalid artifact cursor" }, 400);
    }
    return c.json({
      artifacts: artifactsFor(run).slice(cursor ? 5 : 0), output_fields: ["result", "count"], next_cursor: "",
    });
  });

  app.post("/api/v1/swarm/services/:id/cron/runs", (c) => {
    const serviceID = c.req.param("id");
    const key = c.req.header("Idempotency-Key");
    if (!key?.trim()) {
      return c.json({ error_code: "invalid_argument", error_message: "Idempotency-Key is required" }, 400);
    }
    const previous = acceptedStarts.get(key);
    if (previous) {
      return previous.serviceID === serviceID
        ? c.json({ run_id: previous.runID }, 202)
        : c.json({ error_code: "conflict", error_message: "Idempotency key is in use" }, 409);
    }
    const job = definitions.find((item) => `service-${item.id}` === serviceID);
    if (!job) return notFound(c);
    const run = makeRun(job, `run-${++nextRun}`, -2, "manual");
    runs.unshift(run);
    acceptedStarts.set(key, { serviceID, runID: run.run_id });
    return c.json({ run_id: run.run_id }, 202);
  });
}
