import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createRouter, createWebHistory, RouterView } from "vue-router";
import type { CronArtifact, CronJob, CronLaunchPreview, CronRun, CronSpecSummary } from "../api/cron";
import { i18n, t } from "../i18n";
import { router as appRouter } from "../router";
import { getWebBasePath } from "../runtimeConfig";
import { useConfigStore } from "../stores/config";

vi.hoisted(() => {
  window.matchMedia = () => ({ matches: false }) as MediaQueryList;
});

const recordedAt = "2026-12-13T04:30:00Z";
const reconciledAt = "2026-12-13T04:29:00Z";
const summary: CronSpecSummary = {
  service_id: "service", service_version: 12, image: "example.test/backup:v1", image_digest: "sha256:123",
  mode: "replicated-job", replicas: 1, restart_policy_condition: "none", update_failure_action: "pause",
  schedule: "0 * * * *", effective_tz: "Europe/Moscow", rules_source: "service", output_fields: ["database"],
  env_count: 2, args_count: 0, mounts_count: 1, secrets_count: 1, configs_count: 0,
};
const run: CronRun = {
  run_id: "427", job_id: "backup-job", service_id: "service", spec_summary: summary, schedule_expr: summary.schedule,
  effective_tz: summary.effective_tz, trigger_source: "manual", actor: "", rerun_of: "", stage: "finished",
  status: "skipped", reason: "previous_active", holds_slot: false, blocking_run_id: "", collection_status: "collected",
  collection_reason: "", created_at: "2026-12-13T04:00:00Z", finished_at: recordedAt,
};
const artifact: CronArtifact = {
  artifact_id: "artifact-1", run_id: "427", task_id: "task-1", stream: "stdout", observed_at: recordedAt,
  fields: { database: { type: "string", value: "users" }, artifact_only: { type: "boolean", value: "false" } },
  sanitized_source: '{"database":"users","artifact_only":false}',
};
const job: CronJob = {
  job_id: run.job_id, service_name: "ops_backup", stack_name: "ops", current_service_id: "service",
  service_exists: true, active: true, schedule_expr: "0 * * * *", effective_tz: "Europe/Moscow",
  next_due_times: [], spec_error: "", mapping_error: "invalid_mapping", blocked: false, block_reason: "",
  blocking_run_id: "", last_run: run, last_success_run: { ...run, run_id: "426", status: "succeeded" },
  next_due_at: recordedAt,
};
const preview: CronLaunchPreview = {
  job_id: job.job_id, rerun_of: run.run_id, service_id: "service", service_version: 13, original: summary,
  original_unavailable_reason: "", current: { ...summary, image: "example.test/backup:v2" },
  changed_fields: { image: { original_json: '"example.test/backup:v1"', current_json: '"example.test/backup:v2"' } },
  comparison_scope: "visible_fields_only", next_due_at: recordedAt, can_start: true, block_reason: "", blocking_run_id: "",
};

const cleanup: Array<() => void> = [];
let handlers: Record<string, (url: URL, init?: RequestInit) => Response>;
const fetch = vi.fn(async (path: string, init?: RequestInit) => {
  const url = new URL(path, "http://localhost");
  const apiPath = url.pathname.replace(/^\/swarm(?=\/)/, "");
  const handler = handlers[apiPath];
  if (!handler) throw new Error(`Unexpected request: ${apiPath}`);
  return handler(url, init);
});

beforeEach(() => {
  const service = {
    id: job.current_service_id, name: "backup", full_name: job.service_name, stack: job.stack_name,
    image: summary.image, mode: "replicated", cron: true, configured_replicas: 0,
    replicas: { running: 0, desired: 0 }, updated_at: recordedAt,
  };
  handlers = {
    "/api/v1/swarm/services": () => Response.json({
      services: [service, { ...service, id: "ordinary", name: "api", full_name: "ops_api", cron: false }],
    }),
    "/api/v1/swarm/services/service/tasks": () => Response.json({ tasks: [] }),
    "/api/v1/cron/jobs": () => Response.json({ jobs: [job], last_reconcile_at: reconciledAt }),
    "/api/v1/cron/runs": () => Response.json({ runs: [run], next_cursor: "", schedule_gaps: [] }),
    "/api/v1/cron/runs/427/artifacts": () => Response.json({ artifacts: [artifact], output_fields: ["database"], next_cursor: "" }),
    "/api/v1/cron/jobs/backup-job/preview": () => Response.json(preview),
  };
  fetch.mockClear();
  vi.stubGlobal("fetch", fetch);
});

afterEach(() => {
  i18n.global.locale.value = "en";
  cleanup.splice(0).reverse().forEach((fn) => fn());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function openPage(path = "/realtime", cron = true) {
  const runtime = document.createElement("script");
  runtime.type = "application/json";
  runtime.id = "swarm-deploy-runtime-config";
  runtime.textContent = JSON.stringify({ basePath: "/" });
  document.head.append(runtime);
  window.history.replaceState(null, "", path);
  const history = createWebHistory(getWebBasePath());
  const router = createRouter({ history, routes: appRouter.options.routes });
  const pinia = createPinia();
  useConfigStore(pinia).cronEnabled = cron;

  const wrapper = mount(RouterView, { attachTo: document.body, global: { plugins: [pinia, router], stubs: { Teleport: true } } });
  cleanup.push(() => {
    wrapper.unmount();
    history.destroy();
    runtime.remove();
    window.history.replaceState(null, "", "/");
  });
  await router.isReady();
  await flushPromises();
  return { wrapper, router };
}

function button(wrapper: VueWrapper, label: string) {
  const match = wrapper.findAll("button").find((item) => item.text() === label);
  if (!match) throw new Error(`Missing button: ${label}`);
  return match;
}

async function serviceAction(wrapper: VueWrapper, label: string, service = "backup") {
  await wrapper.get(`[aria-label="${t("realtime.actionsForService", { service })}"]`).trigger("click");
  await button(wrapper, label).trigger("click");
  await flushPromises();
}

async function openHistoryPage() {
  const page = await openPage();
  await serviceAction(page.wrapper, t("cron.historyLink"));
  return page;
}

function artifactToggle(wrapper: VueWrapper, runId = "427") {
  return wrapper.get(`.cron-desktop-cell button[aria-label="${t("cron.artifactsForRun", { runId })}"]`);
}

function notice(code: string, status: number, reason?: string) {
  return Response.json({ error_code: code, error_message: "Backend detail", reason }, { status });
}

function requestURLs(path: string) {
  return fetch.mock.calls.filter(([url]) => url.split("?")[0].endsWith(path)).map(([url]) => new URL(url, "http://localhost"));
}

function mutation(path: string, index = 0) {
  const init = fetch.mock.calls.filter(([url]) => url.endsWith(path))[index]?.[1];
  expect(init?.method).toBe("POST");
  expect(new Headers(init?.headers).get("Content-Type")).toBe("application/json");
  const key = new Headers(init?.headers).get("Idempotency-Key");
  expect(key).toMatch(/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/);
  return { payload: JSON.parse(String(init?.body)), key };
}

describe("Cron actions in Realtime", () => {
  it.each(["en", "ru"] as const)("uses the live flag and localized actions in %s", async (locale) => {
    i18n.global.locale.value = locale;
    const { wrapper } = await openPage();
    await wrapper.get(`[aria-label="${t("realtime.actionsForService", { service: "api" })}"]`).trigger("click");
    expect(wrapper.get(".realtime-actions-menu").text()).not.toContain(t("cron.runNow"));
    await wrapper.get(`[aria-label="${t("realtime.actionsForService", { service: "backup" })}"]`).trigger("click");
    expect(wrapper.get(".realtime-actions-menu").text()).toContain(t("cron.runNow"));
    expect(wrapper.get(".realtime-actions-menu").text()).toContain(t("cron.historyLink"));
    expect(requestURLs("/api/v1/cron/jobs")).toHaveLength(0);
  });

  it("hides Cron actions when the integration is disabled", async () => {
    const { wrapper } = await openPage("/realtime", false);
    await wrapper.get('[aria-label="Actions for backup"]').trigger("click");
    expect(wrapper.get(".realtime-actions-menu").text()).not.toContain(t("cron.historyLink"));
  });

  it("opens a service history from the service page link", async () => {
    const { wrapper, router } = await openPage("/realtime?stack=ops&service=backup&cronHistory=1");
    expect(wrapper.get("#cron-history-title").text()).toBe("backup");
    expect(router.currentRoute.value.query).toEqual({ stack: "ops", service: "backup" });
    expect(requestURLs("/api/v1/cron/runs")[0].searchParams.get("service_name")).toBe("ops_backup");
  });

  it("shows schedule gaps without the coverage panel when the run page is empty", async () => {
    handlers["/api/v1/cron/runs"] = () => Response.json({
      runs: [], next_cursor: "", schedule_gaps: [{ job_id: job.job_id, reason: "schedule_changed", from: reconciledAt, to: recordedAt, count: 2 }],
      coverage: { incomplete_observations: 3, unmapped_jobs: 4, pending_collections: 5, last_incomplete_at: recordedAt },
    });
    const { wrapper } = await openHistoryPage();
    expect(wrapper.text()).toContain("No matching Cron runs.");
    expect(wrapper.text()).not.toContain(t("cron.incompleteCoverage"));
    expect(wrapper.text()).toContain("Missed occurrences: 2");
    expect(wrapper.text()).toContain(`${reconciledAt} – ${recordedAt} (UTC)`);
  });

  it("loads artifacts only for the expanded run on the current history page", async () => {
    handlers["/api/v1/cron/runs"] = (url) => Response.json(url.searchParams.has("cursor")
      ? { runs: [{ ...run, run_id: "428" }], next_cursor: "", schedule_gaps: [] }
      : { runs: [run], next_cursor: "opaque=1+2", schedule_gaps: [] });
    handlers["/api/v1/cron/runs/428/artifacts"] = () => Response.json({
      artifacts: [{ ...artifact, run_id: "428" }], output_fields: [], next_cursor: "",
    });
    const { wrapper, router } = await openHistoryPage();
    const drawer = wrapper.get('[aria-labelledby="cron-history-title"]');
    expect(requestURLs("/artifacts")).toHaveLength(0);

    await button(wrapper, "Next").trigger("click");
    await flushPromises();
    const selected = artifactToggle(wrapper, "428");
    expect(selected.attributes("aria-expanded")).toBe("false");
    await wrapper.get(".cron-run-row .cron-status-stack").trigger("click");
    await flushPromises();

    expect(wrapper.get('[aria-labelledby="cron-history-title"]').element).toBe(drawer.element);
    expect(wrapper.get(".cron-artifacts-row").text()).toContain("users");
    expect(wrapper.get(".cron-responsive-table th.cron-mobile-cell").attributes("colspan")).toBe("4");
    expect(wrapper.get(".cron-run-row td.cron-mobile-cell").attributes("colspan")).toBe("4");
    expect(wrapper.get(".cron-artifacts-row > td").attributes("colspan")).toBe("4");
    expect(selected.attributes("aria-expanded")).toBe("true");
    expect(requestURLs("/api/v1/cron/runs/428/artifacts")).toHaveLength(1);
    expect(requestURLs("/api/v1/cron/runs/427/artifacts")).toHaveLength(0);
    expect(requestURLs("/api/v1/cron/runs/428")).toHaveLength(0);
    expect(router.currentRoute.value.fullPath).toBe("/realtime");

    await selected.trigger("click");
    expect(wrapper.find(".cron-artifacts-row").exists()).toBe(false);
    expect(selected.attributes("aria-expanded")).toBe("false");

    const requests = requestURLs("/api/v1/cron/runs");
    expect(requests).toHaveLength(2);
    expect(requests[0].searchParams.get("stack_name")).toBe("ops");
    expect(requests[0].searchParams.get("service_name")).toBe("ops_backup");
    expect(requests[1].searchParams.get("cursor")).toBe("opaque=1+2");
    expect(requestURLs("/api/v1/cron/jobs")).toHaveLength(0);
  });

  it("retries an unavailable history page", async () => {
    handlers["/api/v1/cron/runs"] = () => notice("cron_unavailable", 503);
    const { wrapper } = await openHistoryPage();
    expect(wrapper.get('[role="alert"]').text()).toContain(t("cron.unavailable"));
    expect(wrapper.text()).not.toContain(t("cron.noRuns"));
    handlers["/api/v1/cron/runs"] = () => Response.json({ runs: [run], schedule_gaps: [], next_cursor: "" });
    await button(wrapper, "Retry").trigger("click");
    await flushPromises();
    expect(artifactToggle(wrapper).isVisible()).toBe(true);
  });

  it.each(["en", "ru"] as const)("labels the row action and shows an empty result in %s", async (locale) => {
    i18n.global.locale.value = locale;
    handlers["/api/v1/cron/runs/427/artifacts"] = () => Response.json({ artifacts: [], output_fields: [], next_cursor: "" });
    const { wrapper } = await openHistoryPage();
    const selected = artifactToggle(wrapper);
    expect(selected.get("time").text()).toBe(selected.text());
    await selected.trigger("click");
    await flushPromises();
    expect(wrapper.get(".cron-artifacts-row").text()).toBe(t("cron.noArtifacts"));
    expect(wrapper.find('[role="tablist"]').exists()).toBe(false);
  });

  it("retains loaded artifacts and retries a failed continuation", async () => {
    handlers["/api/v1/cron/runs/427/artifacts"] = (url) => url.searchParams.has("cursor")
      ? notice("cron_unavailable", 503)
      : Response.json({ artifacts: [artifact], output_fields: ["rule_only"], next_cursor: "artifact-page-2" });
    const { wrapper } = await openHistoryPage();
    await artifactToggle(wrapper).trigger("click");
    await flushPromises();
    const row = wrapper.get(".cron-artifacts-row");
    expect(row.get('table[aria-label="Artifacts"]').text()).toContain("users");
    expect(row.get('[role="alert"]').text()).toContain(t("cron.unavailable"));
    handlers["/api/v1/cron/runs/427/artifacts"] = () => Response.json({
      artifacts: [{ ...artifact, artifact_id: "artifact-2", fields: { result: { type: "string", value: "retried" } } }],
      output_fields: ["metadata_only"], next_cursor: "",
    });
    await button(wrapper, "Retry").trigger("click");
    await flushPromises();
    const table = row.get('table[aria-label="Artifacts"]');
    expect(table.text()).toContain("retried");
    expect(table.text()).toContain("users");
    expect(table.text()).toContain("rule_only");
    expect(table.text()).toContain("metadata_only");
    expect(table.text()).not.toContain(artifact.sanitized_source);
    expect(requestURLs("/artifacts").map((url) => url.searchParams.get("cursor")))
      .toEqual([null, "artifact-page-2", "artifact-page-2"]);
  });
});

describe("Manual Cron launches", () => {
  it("starts immediately and reuses the idempotency key after a failed request", async () => {
    const startPath = "/api/v1/cron/jobs/backup-job/runs";
    handlers[startPath] = () => notice("cron_unavailable", 503);
    const { wrapper, router } = await openPage();
    await serviceAction(wrapper, "Run now");
    expect(wrapper.get('[role="alert"]').text()).toContain(t("cron.unavailable"));
    expect(mutation(startPath).payload).toEqual({ service_id: "service", service_version: 13 });
    handlers[startPath] = () => Response.json(run, { status: 202 });
    await serviceAction(wrapper, "Run now");
    expect(mutation(startPath, 1)).toEqual(mutation(startPath));
    expect(requestURLs("/preview")).toHaveLength(1);
    expect(router.currentRoute.value.fullPath).toBe("/realtime");
    expect(wrapper.get(".realtime-cron-notice").text()).toContain(t("cron.launchAccepted", { service: "backup" }));
    expect(requestURLs("/api/v1/cron/runs/427")).toHaveLength(0);
    await button(wrapper, t("cron.historyLink")).trigger("click");
    await flushPromises();
    expect(wrapper.get("#cron-history-title").text()).toBe("backup");
    expect(artifactToggle(wrapper).attributes("aria-expanded")).toBe("true");
    expect(wrapper.get(".cron-artifacts-row").text()).toContain("users");
  });

  it("shows a blocked preview without submitting a run", async () => {
    handlers["/api/v1/cron/jobs/backup-job/preview"] = () => Response.json({ ...preview, can_start: false, block_reason: "previous_active", blocking_run_id: "427" });
    const { wrapper } = await openPage();
    await serviceAction(wrapper, "Run now");
    expect(wrapper.get('[role="alert"]').text()).toContain(t("cron.launchBlocked"));
    expect(requestURLs("/api/v1/cron/jobs/backup-job/runs")).toHaveLength(0);
  });

  it("rejects a preview that belongs to a recreated service", async () => {
    handlers["/api/v1/cron/jobs/backup-job/preview"] = () => Response.json({ ...preview, service_id: "new-service" });
    const { wrapper } = await openPage();
    await serviceAction(wrapper, "Run now");
    expect(wrapper.get('[role="alert"]').text()).toContain(t("cron.reasons.stale_preview"));
    expect(requestURLs("/api/v1/cron/jobs/backup-job/runs")).toHaveLength(0);
  });
});
