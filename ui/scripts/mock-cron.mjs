// In-memory Cron Controller fixtures for the mock UI.
export function registerCronMocks(app) {
  const time = (minutes) => new Date(Date.now() + minutes * 60_000).toISOString();
  const definitions = [
    { id: "backup", name: "ops_backup", stack: "ops", schedule: "0 * * * *", image: "example.test/backup:v2" },
    { id: "reports", name: "analytics_daily-report", stack: "analytics", schedule: "0 6 * * *", image: "example.test/reports:v1" },
    { id: "cleanup", name: "ops_cleanup", stack: "ops", schedule: "30 2 * * *", image: "example.test/cleanup:v1" },
  ];
  const summary = (job) => ({
    service_id: `service-${job.id}`, service_version: 12, image: job.image, image_digest: "sha256:0123456789abcdef",
    mode: "replicated-job", replicas: 1, restart_policy_condition: "none", update_failure_action: "pause",
    schedule: job.schedule, effective_tz: "Europe/Moscow", rules_source: "service", output_fields: ["result", "count"],
    env_count: 2, args_count: 1, mounts_count: 1, secrets_count: 1, configs_count: 0,
  });
  const makeRun = (job, id, status, minutes, source = "scheduler") => ({
    run_id: id, job_id: job.id, service_id: `service-${job.id}`, spec_summary: summary(job),
    schedule_expr: job.schedule, effective_tz: "Europe/Moscow", trigger_source: source,
    actor: source === "manual" ? "admin" : "", rerun_of: "", stage: "finished", status,
    reason: "", holds_slot: false, blocking_run_id: "", collection_status: "collected", collection_reason: "",
    scheduled_at: time(minutes), created_at: time(minutes), started_at: time(minutes + 1), finished_at: time(minutes + 2),
    updated_at: time(minutes + 2),
  });
  const runs = [makeRun(definitions[0], "run-1042", "succeeded", -30),
    makeRun(definitions[0], "run-1039", "succeeded", -90, "manual"),
    makeRun(definitions[1], "run-1041", "failed", -120), makeRun(definitions[2], "run-1040", "succeeded", -300)];
  const getJob = (id) => definitions.find((item) => item.id === id);
  const getRun = (id) => runs.find((item) => item.run_id === id);
  const notFound = (c) => c.json({ error_code: "not_found", error_message: "Cron resource not found" }, 404);
  const artifactsFor = (run) => [{
    artifact_id: `artifact-${run.run_id}`, run_id: run.run_id, task_id: `task-${run.run_id}`, stream: "stdout",
    observed_at: run.finished_at, fields: { result: { type: "string", value: run.status === "failed" ? "error" : "ok" },
      count: { type: "number", value: "42" } }, sanitized_source: JSON.stringify({ result: run.status === "failed" ? "error" : "ok", count: 42 }),
  }];
  const matchesField = (artifact, query) => {
    if (!query.field_name) return true;
    const value = artifact.fields[query.field_name];
    return !!value && (!query.field_type || value.type === query.field_type) && value.value === query.field_value;
  };
  app.get("/api/v1/cron/jobs", (c) => c.json({ jobs: definitions.map((job) => {
    const jobRuns = runs.filter((run) => run.job_id === job.id);
    return { job_id: job.id, service_name: job.name, stack_name: job.stack, current_service_id: `service-${job.id}`,
      service_exists: true, active: true, schedule_expr: job.schedule, effective_tz: "Europe/Moscow",
      next_due_at: time(30), next_due_times: [time(30), time(90)], spec_error: "", mapping_error: "", blocked: false,
      block_reason: "", blocking_run_id: "", observed_version: 12, last_reconcile_at: time(-1),
      last_run: jobRuns[0], last_success_run: jobRuns.find((run) => run.status === "succeeded") };
  }), last_reconcile_at: time(-1) }));
  app.get("/api/v1/cron/runs", (c) => {
    const q = c.req.query();
    const params = new URL(c.req.url).searchParams;
    const filtered = runs.filter((run) => {
      const job = getJob(run.job_id);
      return (!q.job_id || run.job_id === q.job_id) && (!q.stack_name || job.stack === q.stack_name) &&
        (!q.service_name || job.name === q.service_name) && (!params.getAll("status").length || params.getAll("status").includes(run.status)) &&
        (!params.getAll("source").length || params.getAll("source").includes(run.trigger_source)) &&
        (!q.from || run.created_at >= q.from) && (!q.to || run.created_at <= q.to) &&
        artifactsFor(run).some((artifact) => matchesField(artifact, q));
    });
    return c.json({ runs: filtered, next_cursor: "", schedule_gaps: [],
      coverage: { incomplete_observations: 0, unmapped_jobs: 0, pending_collections: 0 }, last_reconcile_at: time(-1) });
  });
  app.get("/api/v1/cron/runs/:id", (c) => {
    const run = getRun(c.req.param("id"));
    if (!run) return notFound(c);
    const task = { task_id: `task-${run.run_id}`, run_id: run.run_id, slot: 1, desired_state: "complete",
      state: run.status === "failed" ? "failed" : "complete", node_id: "node-1", node_os: "linux", node_arch: "amd64",
      image: run.spec_summary.image, image_digest: run.spec_summary.image_digest, exit_code: run.status === "failed" ? 1 : 0,
      error_message: "", started_at: run.started_at, finished_at: run.finished_at,
      rules: { source: "service", output_fields: ["result", "count"] }, collection_status: "collected",
      collection_reason: "", collection_attempts: 1, tty: false };
    return c.json({ run, tasks: [task], reruns: runs.filter((item) => item.rerun_of === run.run_id),
      ...(run.rerun_of ? { original_run: getRun(run.rerun_of) } : {}), artifacts: artifactsFor(run), artifacts_next_cursor: "",
      can_resolve: false, resolve_block_reason: "", current_service_id: run.service_id, current_service_version: 12,
      service_removed: false, slot_held: false, last_reconcile_at: time(-1) });
  });
  app.get("/api/v1/cron/runs/:id/artifacts", (c) => {
    const run = getRun(c.req.param("id"));
    return run ? c.json({ artifacts: artifactsFor(run).filter((item) => matchesField(item, c.req.query())),
      output_fields: ["result", "count"], next_cursor: "" }) : notFound(c);
  });
  app.get("/api/v1/cron/runs/:id/tasks/:task/logs", (c) => {
    const run = getRun(c.req.param("id"));
    if (!run || c.req.param("task") !== `task-${run.run_id}`) return notFound(c);
    return c.json({ availability: "available", reason: "", truncated: false, lines: [
      { timestamp: run.started_at, stream: "stdout", text: "Starting scheduled job" },
      { timestamp: run.finished_at, stream: run.status === "failed" ? "stderr" : "stdout",
        text: run.status === "failed" ? "Job failed: upstream unavailable" : "Job completed successfully" },
    ] });
  });
  app.get("/api/v1/cron/jobs/:id/preview", (c) => {
    const job = getJob(c.req.param("id"));
    if (!job) return notFound(c);
    const original = getRun(c.req.query("rerun_of"));
    return c.json({ job_id: job.id, rerun_of: original?.run_id ?? "", service_id: `service-${job.id}`, service_version: 12,
      ...(original ? { original: original.spec_summary } : {}), original_unavailable_reason: "", current: summary(job),
      changed_fields: {}, comparison_scope: "visible_fields_only", next_due_at: time(30), can_start: true,
      block_reason: "", blocking_run_id: "" });
  });
  function start(c, job, original) {
    if (!job) return notFound(c);
    const run = makeRun(job, `run-${Date.now()}`, "succeeded", -2, original ? "rerun" : "manual");
    if (original) run.rerun_of = original.run_id;
    runs.unshift(run);
    return c.json(run, 202);
  }
  app.post("/api/v1/cron/jobs/:id/runs", (c) => start(c, getJob(c.req.param("id"))));
  app.post("/api/v1/cron/runs/:id/rerun", (c) => {
    const original = getRun(c.req.param("id"));
    return original ? start(c, getJob(original.job_id), original) : notFound(c);
  });
  app.post("/api/v1/cron/runs/:id/resolve", (c) => {
    const run = getRun(c.req.param("id"));
    if (!run) return notFound(c);
    run.holds_slot = false;
    return c.json(run);
  });
}
