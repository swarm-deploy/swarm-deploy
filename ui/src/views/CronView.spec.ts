import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createRouter, createWebHistory, RouterView } from "vue-router";
import type { CronArtifact, CronJob, CronLaunchPreview, CronRun, CronRunDetails, CronRunTask, CronSpecSummary } from "../api/cron";
import { i18n, t } from "../i18n";
import { router as appRouter } from "../router";
import * as assistantRouting from "../router/assistant";
import { getWebBasePath } from "../runtimeConfig";
import { useAssistantStore } from "../stores/assistant";
import { formatDate } from "../utils/format";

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
const task: CronRunTask = {
  task_id: "task-1", run_id: "427", slot: 1, desired_state: "complete", state: "complete",
  node_id: "node-1", node_os: "linux", node_arch: "amd64", image: summary.image, image_digest: summary.image_digest,
  exit_code: 0, error_message: "", started_at: "2026-12-13T04:29:30Z", finished_at: recordedAt,
  collection_status: "collected", collection_reason: "", collection_attempts: 1, tty: false,
  rules: { source: "service", output_fields: ["database", "rule_only"] },
};
const artifact: CronArtifact = {
  artifact_id: "artifact-1", run_id: "427", task_id: task.task_id, stream: "stdout", observed_at: recordedAt,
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
const initialDetails: CronRunDetails = {
  run, tasks: [task], artifacts: [artifact], original_run: { ...run, run_id: "426" }, reruns: [{ ...run, run_id: "428" }],
  artifacts_next_cursor: "artifact-page-2", can_resolve: false, resolve_block_reason: "",
  current_service_id: "service", current_service_version: 12, service_removed: false, slot_held: false,
};
const preview: CronLaunchPreview = {
  job_id: job.job_id, rerun_of: run.run_id, service_id: "service", service_version: 13, original: summary,
  original_unavailable_reason: "", current: { ...summary, image: "example.test/backup:v2" },
  changed_fields: { image: { original_json: '"example.test/backup:v1"', current_json: '"example.test/backup:v2"' } },
  comparison_scope: "visible_fields_only", next_due_at: recordedAt, can_start: true, block_reason: "", blocking_run_id: "",
};

const cleanup: Array<() => void> = [];
let details: CronRunDetails;
let handlers: Record<string, (url: URL, init?: RequestInit) => Response>;
const fetch = vi.fn(async (path: string, init?: RequestInit) => {
  const url = new URL(path, "http://localhost");
  const apiPath = url.pathname.replace(/^\/swarm(?=\/)/, "");
  const handler = handlers[apiPath];
  if (!handler) throw new Error(`Unexpected request: ${apiPath}`);
  return handler(url, init);
});

beforeEach(() => {
  details = initialDetails;
  handlers = {
    "/api/v1/cron/jobs": () => Response.json({ jobs: [job], last_reconcile_at: reconciledAt }),
    "/api/v1/cron/runs": () => Response.json({ runs: [run], next_cursor: "", schedule_gaps: [] }),
    "/api/v1/cron/runs/427": () => Response.json(details),
    "/api/v1/cron/runs/427/artifacts": () => Response.json({ artifacts: [], output_fields: [], next_cursor: "" }),
    "/api/v1/cron/runs/427/tasks/task-1/logs": () => Response.json({ availability: "available", reason: "", truncated: false, lines: [] }),
    "/api/v1/cron/runs/426": () => Response.json({ ...details, run: { ...run, run_id: "426" }, original_run: undefined }),
    "/api/v1/cron/runs/428": () => Response.json({ ...details, run: { ...run, run_id: "428", rerun_of: "427" } }),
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

async function openPage(path: string, basePath = "/", assistant = false) {
  const runtime = document.createElement("script");
  runtime.type = "application/json";
  runtime.id = "swarm-deploy-runtime-config";
  runtime.textContent = JSON.stringify({ basePath });
  document.head.append(runtime);
  window.history.replaceState(null, "", path);
  const history = createWebHistory(getWebBasePath());
  const router = createRouter({ history, routes: appRouter.options.routes });
  const pinia = createPinia();
  const assistantStore = useAssistantStore(pinia);
  assistantStore.enabled = assistant;

  const wrapper = mount(RouterView, { attachTo: document.body, global: { plugins: [pinia, router] } });
  cleanup.push(() => {
    wrapper.unmount();
    history.destroy();
    runtime.remove();
    window.history.replaceState(null, "", "/");
  });
  await router.isReady();
  await flushPromises();
  return { wrapper, router, assistantStore };
}

function button(wrapper: VueWrapper, label: string) {
  const match = wrapper.findAll("button").find((item) => item.text() === label);
  if (!match) throw new Error(`Missing button: ${label}`);
  return match;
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

describe("Cron run history and routing", () => {
  it("shows the cron expression without the CRON_TZ prefix", async () => {
    handlers["/api/v1/cron/jobs"] = () => Response.json({ jobs: [{ ...job, schedule_expr: "CRON_TZ=Europe/Moscow 0 0 * * *" }], last_reconcile_at: reconciledAt });
    const { wrapper } = await openPage("/cron");
    const table = wrapper.get('table[aria-label="Jobs"]');
    expect(table.findAll("code").map((code) => code.text())).toEqual(["0 0 * * *", "0 0 * * *"]);
    expect(table.text()).toContain("Europe/Moscow");
    expect(table.text()).not.toContain("CRON_TZ=");
  });

  it("defaults /cron to Jobs without reconciliation status or refresh", async () => {
    const { wrapper } = await openPage("/cron");
    expect(wrapper.get('[role="tab"][aria-selected="true"]').text()).toBe("Jobs");
    expect(wrapper.get('table[aria-label="Jobs"]').text()).toContain("ops_backup");
    expect(wrapper.get('table[aria-label="Jobs"] thead th').text()).toBe("Service");
    const mobileDetails = wrapper.get('table[aria-label="Jobs"] tbody .cron-mobile-details');
    expect(mobileDetails.findAll("dt").map((item) => item.text())).toContain("Last run status:");
    expect(mobileDetails.findAll("div")[1].find("a").text()).toBe(formatDate(run.finished_at));
    expect(mobileDetails.findAll("div")[2].text()).toContain("Skipped");
    expect(wrapper.get(".cron-header-row").text()).not.toContain("Refresh");
    expect(wrapper.get(".cron-header-row").text()).not.toContain(formatDate(reconciledAt));
    expect(requestURLs("/api/v1/cron/jobs")).toHaveLength(1);
  });

  it("shows Runs without reconciliation status or refresh", async () => {
    const { wrapper } = await openPage("/cron/runs");
    expect(wrapper.get(".cron-header-row").text()).not.toContain("Refresh");
    expect(wrapper.get(".cron-header-row").text()).not.toContain(formatDate(reconciledAt));
  });

  it("shows the remaining filters and hides artifact filters when empty", async () => {
    details = { ...details, artifacts: [], artifacts_next_cursor: "" };
    const { wrapper } = await openPage("/cron/runs");
    expect(wrapper.text()).not.toContain("More filters");
    expect(wrapper.text()).not.toContain("All stacks");
    expect(wrapper.find('summary[aria-label="Job / service"]').exists()).toBe(true);
    const table = wrapper.get('table[aria-label="Runs"]');
    expect(table.findAll("th.cron-desktop-cell").map((th) => th.text())).toEqual(["Time", "Service", "Trigger source", "Status", "Duration"]);
    expect(table.find("tbody a").exists()).toBe(false);

    await wrapper.get('table[aria-label="Runs"] tbody tr').trigger("click");
    await flushPromises();
    expect(wrapper.find(".cron-artifact-filters").exists()).toBe(false);
    expect(wrapper.text()).toContain(t("cron.noArtifacts"));
  });

  it.each(["/", "/swarm"])("opens run 427 on a direct load under %s", async (base) => {
    const prefix = base === "/" ? "" : base;
    const { wrapper, router } = await openPage(`${prefix}/cron/runs/427`, base);
    expect(router.currentRoute.value.name).toBe("cron-run-details");
    expect(wrapper.get('[role="tab"][aria-selected="true"]').text()).toBe("Runs");
    const drawer = wrapper.get('[role="dialog"]');
    expect(drawer.find(".app-drawer-close").exists()).toBe(true);
    expect(drawer.get(".app-drawer-header").text()).toContain("Run details · ops");
    expect(drawer.get(".app-drawer-header").text()).not.toContain("Manual");
    expect(drawer.get(".app-drawer-header").text()).not.toContain("Skipped");
    expect(drawer.get("#cron-run-status-panel .cron-run-fields").text()).toContain("Skipped");
    expect(drawer.get("h2").text()).toBe("backup");
    expect(drawer.get("h2").attributes("title")).toBe("ops_backup");
    expect(drawer.get("header").text()).not.toContain("Run #427");
    expect(drawer.get("header").find('[aria-label="Copy run ID"]').exists()).toBe(false);
    expect(drawer.text()).toContain("No authentication");
    expect(drawer.text()).toContain("A previous run is active.");
    expect(drawer.get(`a[href="${prefix}/cron/runs/426"]`).text()).toBe("Original run #426");
    await drawer.get(`a[href="${prefix}/cron/runs/428"]`).trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.params.runID).toBe("428");
    expect(fetch).toHaveBeenCalledWith(`${prefix}/api/v1/cron/runs/428`, undefined);
  });

  it("uses persistent URL filters and distinguishes explicitly empty artifact data", async () => {
    const { router, wrapper } = await openPage("/cron/runs?stack_name=ops&service_name=ops_backup&job_id=backup-job&status=skipped&status=missed&source=manual&from=2026-12-11T00:00:00Z&to=2026-12-14T00:00:00Z&field_name=result&field_type=string&field_value=&other=preserved");
    const [url] = requestURLs("/api/v1/cron/runs");
    expect(url.searchParams.get("stack_name")).toBe("ops");
    expect(url.searchParams.get("service_name")).toBe("ops_backup");
    expect(url.searchParams.get("job_id")).toBe("backup-job");
    expect(url.searchParams.getAll("status")).toEqual(["skipped", "missed"]);
    expect(url.searchParams.get("source")).toBe("manual");
    expect(url.searchParams.get("from")).toBe("2026-12-11T00:00:00Z");
    expect(url.searchParams.get("to")).toBe("2026-12-14T00:00:00Z");
    expect(url.searchParams.get("field_type")).toBe("string");
    expect(url.searchParams.get("field_value")).toBe("");
    expect(wrapper.find(".cron-empty-field").exists()).toBe(false);
    expect(wrapper.get('table[aria-label="Runs"] tbody td:nth-child(5)').text()).toBe(t("common.notApplicable"));
    expect(router.currentRoute.value.query.other).toBe("preserved");
    expect(wrapper.text()).not.toContain(t("cron.clearFilters"));
  });

  it("shows a validation notice instead of sending a partial artifact filter from the URL", async () => {
    const { wrapper } = await openPage("/cron/runs?field_name=result");
    expect(wrapper.get('[role="alert"]').text()).toMatch(/both a valid artifact field name and a value/);
    expect(requestURLs("/api/v1/cron/runs")).toHaveLength(0);
  });

  it("shows schedule gaps without the coverage panel when the run page is empty", async () => {
    handlers["/api/v1/cron/runs"] = () => Response.json({
      runs: [], next_cursor: "", schedule_gaps: [{ job_id: job.job_id, reason: "schedule_changed", from: reconciledAt, to: recordedAt, count: 2 }],
      coverage: { incomplete_observations: 3, unmapped_jobs: 4, pending_collections: 5, last_incomplete_at: recordedAt },
    });
    const { wrapper } = await openPage("/cron/runs");
    expect(wrapper.text()).toContain("No matching Cron runs.");
    expect(wrapper.text()).not.toContain(t("cron.incompleteCoverage"));
    expect(wrapper.text()).toContain("Missed occurrences: 2");
    expect(wrapper.text()).toContain(`${reconciledAt} – ${recordedAt} (UTC)`);
  });

  it("pages through runs and opens details from a row", async () => {
    handlers["/api/v1/cron/runs"] = (url) => Response.json(url.searchParams.has("cursor")
      ? { runs: [{ ...run, run_id: "428" }], next_cursor: "", schedule_gaps: [] }
      : { runs: [run], next_cursor: "opaque=1+2", schedule_gaps: [] });
    const { wrapper, router } = await openPage("/cron/runs");
    await button(wrapper, "Next").trigger("click");
    await flushPromises();
    expect(requestURLs("/api/v1/cron/runs").at(-1)?.searchParams.get("cursor")).toBe("opaque=1+2");
    expect(wrapper.get('table[aria-label="Runs"] tbody tr').attributes("aria-label")).toBe("Run #428");
    await button(wrapper, "Previous").trigger("click");
    await flushPromises();
    expect(requestURLs("/api/v1/cron/runs").at(-1)?.searchParams.has("cursor")).toBe(false);
    await wrapper.get('table[aria-label="Runs"] tbody tr').trigger("keydown.enter");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/cron/runs/427");
    expect(wrapper.find('[role="dialog"]').exists()).toBe(true);
  });

  it("shows an outage and last known reconciliation, then retries the same page", async () => {
    handlers["/api/v1/cron/runs"] = () => notice("cron_unavailable", 503);
    const { wrapper } = await openPage("/cron/runs");
    expect(wrapper.get('[role="alert"]').text()).toContain(t("cron.unavailable"));
    expect(wrapper.get('[role="alert"]').text()).toContain(formatDate(reconciledAt));
    expect(wrapper.text()).not.toContain(t("cron.noRuns"));
    handlers["/api/v1/cron/runs"] = () => Response.json({ runs: [run], schedule_gaps: [], next_cursor: "" });
    await button(wrapper, "Retry").trigger("click");
    await flushPromises();
    expect(wrapper.get('table[aria-label="Runs"]').text()).toContain("ops_backup");
  });

  it("shows disabled history and distinguishes an unknown run", async () => {
    handlers["/api/v1/cron/runs"] = () => notice("cron_disabled", 404);
    handlers["/api/v1/cron/runs/427"] = () => notice("not_found", 404);
    const { wrapper } = await openPage("/cron/runs/427");
    expect(wrapper.get('#cron-runs-panel [role="alert"]').text()).toContain(t("cron.disabled"));
    expect(wrapper.get('[role="dialog"] [role="alert"]').text()).toBe(t("cron.notFound"));
    expect(wrapper.text()).not.toContain(t("cron.noRuns"));
  });
});

describe("Cron run details", () => {
  it.each([
    ["en", ["Overview", "Artifacts"]],
    ["ru", ["Обзор", "Артефакты"]],
  ] as const)("shows accessible localized tabs in %s", async (locale, labels) => {
    i18n.global.locale.value = locale;
    const { wrapper } = await openPage("/cron/runs/427");
    const drawer = wrapper.get('[role="dialog"]');
    const tabs = drawer.findAll('[role="tab"]');
    expect(tabs.map((tab) => tab.text())).toEqual(labels);
    expect(tabs[0].attributes("aria-selected")).toBe("true");
    expect(drawer.get('#cron-run-status-panel').isVisible()).toBe(true);
    expect(drawer.get('#cron-run-artifacts-panel').isVisible()).toBe(false);
    await tabs[0].trigger("keydown", { key: "ArrowRight" });
    expect(tabs[1].attributes("aria-selected")).toBe("true");
    expect(drawer.get('#cron-run-artifacts-panel').isVisible()).toBe(true);
    expect(drawer.get('#cron-run-status-panel').isVisible()).toBe(false);
  });

  it.each(["en", "ru"] as const)("groups run details into localized sections in %s", async (locale) => {
    i18n.global.locale.value = locale;
    const { wrapper } = await openPage("/cron/runs/427");
    const overview = wrapper.get("#cron-run-status-panel");
    const sections = overview.findAll("section");
    expect(sections.map((section) => section.get("h4").text())).toEqual([
      t("common.runtime"), t("common.timestamps"), t("common.identifiers"),
    ]);
    expect(sections[0].findAll("dt").map((term) => term.text())).toEqual([
      t("common.status"), t("common.duration"), t("cron.source"),
    ]);
    expect(sections[0].find(".app-status-badge-dot").exists()).toBe(true);
    expect(sections[1].findAll("time").map((time) => time.text())).toEqual([
      formatDate(run.started_at), formatDate(run.finished_at),
    ]);
    expect(sections[2].findAll("code").map((code) => code.attributes("title"))).toEqual([
      run.job_id, run.service_id,
    ]);
  });

  it("copies full identifiers and omits the copy action for a missing service ID", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    details = { ...details, run: { ...run, job_id: "f47ebe8a-096f-403f-b070-8bab44a6a54f", service_id: "" } };
    const { wrapper } = await openPage("/cron/runs/427");
    const identifiers = wrapper.get("#cron-run-identifiers-title").element.parentElement!;
    expect(identifiers.querySelectorAll(".app-copy-button")).toHaveLength(1);
    await wrapper.get('[aria-label="Copy job id"]').trigger("click");
    expect(writeText).toHaveBeenCalledWith(details.run!.job_id);
    expect(wrapper.find('[aria-label="Job ID copied"]').exists()).toBe(true);
    expect(wrapper.get("h2#cron-run-title").text()).toBe(details.run!.job_id);
  });

  it("opens the artifacts tab from an artifacts link", async () => {
    const { wrapper } = await openPage("/cron/runs/427#cron-artifacts");
    expect(wrapper.get('#cron-run-artifacts-tab').attributes('aria-selected')).toBe('true');
    expect(wrapper.get('#cron-run-artifacts-panel').isVisible()).toBe(true);
  });

  it("shows artifact fields without loading task logs", async () => {
    handlers["/api/v1/cron/runs/427/artifacts"] = () => Response.json({
      artifacts: [{ ...artifact, artifact_id: "artifact-2", fields: { second_page: { type: "string", value: "archive" } } }],
      output_fields: ["second_page", "metadata_only"], next_cursor: "",
    });
    const { wrapper } = await openPage("/cron/runs/427");
    const table = () => wrapper.get('table[aria-label="Artifacts"]');
    expect(table().findAll("th.cron-artifacts-desktop-cell").map((th) => th.text())).toEqual(["Time", "database", "rule_only", "second_page", "metadata_only", "artifact_only"]);
    expect(table().get(".cron-artifacts-mobile-summary").text()).toContain("database");
    expect(table().text()).not.toContain("stdout");
    expect(table().text()).toContain("archive");
    expect(requestURLs("/artifacts").at(-1)?.searchParams.get("cursor")).toBe("artifact-page-2");
    expect(wrapper.find('nav[aria-label="Artifact pages"]').exists()).toBe(false);
    expect(table().text()).not.toContain(artifact.sanitized_source);
    expect(table().find("button").exists()).toBe(false);
    expect(requestURLs("/tasks/task-1/logs")).toHaveLength(0);
  });

  it("shows artifacts without filter controls", async () => {
    const { wrapper } = await openPage("/cron/runs/427");
    const drawer = wrapper.get('[role="dialog"]');
    expect(drawer.find(".cron-artifact-filters").exists()).toBe(false);
    expect(drawer.find('table[aria-label="Artifacts"]').exists()).toBe(true);
    expect(requestURLs("/artifacts")).toHaveLength(1);
  });

  it("retains loaded artifacts and retries a failed continuation", async () => {
    handlers["/api/v1/cron/runs/427/artifacts"] = () => notice("cron_unavailable", 503);
    const { wrapper } = await openPage("/cron/runs/427");
    await wrapper.get('#cron-run-artifacts-tab').trigger('click');
    expect(wrapper.get('table[aria-label="Artifacts"]').text()).toContain("users");
    expect(wrapper.get('#cron-run-artifacts-panel [role="alert"]').text()).toContain(t("cron.unavailable"));
    handlers["/api/v1/cron/runs/427/artifacts"] = () => Response.json({
      artifacts: [{ ...artifact, artifact_id: "artifact-2", fields: { result: { type: "string", value: "retried" } } }],
      output_fields: [], next_cursor: "",
    });
    await button(wrapper, "Retry").trigger("click");
    await flushPromises();
    expect(wrapper.get('table[aria-label="Artifacts"]').text()).toContain("retried");
    expect(requestURLs("/artifacts")).toHaveLength(2);
  });

  it("only gives Assistant the run identifier", async () => {
    const ask = vi.spyOn(assistantRouting, "openNewAssistantChat");
    const { wrapper, router, assistantStore } = await openPage("/cron/runs/427", "/", true);
    await button(wrapper, "Ask Assistant").trigger("click");
    await flushPromises();
    expect(ask).toHaveBeenCalledWith(router);
    expect(router.currentRoute.value.query).toEqual({ assistant: "new" });
    expect(router.currentRoute.value.name).toBe("cron-runs");
    expect(wrapper.find('[aria-labelledby="cron-run-title"]').exists()).toBe(false);
    expect(assistantStore.prefilledPrompt).toBe(t("cron.askAssistantPrompt", { runId: "427" }));
    expect(assistantStore.prefilledPrompt).not.toContain("example output line");
    expect(assistantStore.prefilledPrompt).not.toContain("pageContext");
  });

  it("explains why a held slot cannot be resolved", async () => {
    details = { ...details, slot_held: true, can_resolve: false, resolve_block_reason: "unsafe_idle" };
    const { wrapper } = await openPage("/cron/runs/427");
    expect(wrapper.text()).toContain(t("cron.resolveBlocked"));
    expect(wrapper.text()).toContain(t("cron.reasons.unsafe_idle"));
    expect(wrapper.findAll("button").map((item) => item.text())).not.toContain("Resolve lock");
  });
});

describe("Cron confirmations", () => {
  it("reruns immediately using the current preview", async () => {
    const rerunPath = "/api/v1/cron/runs/427/rerun";
    handlers[rerunPath] = () => Response.json({ ...run, run_id: "428" }, { status: 202 });
    const { wrapper, router } = await openPage("/cron/runs/427");
    await button(wrapper, "Rerun").trigger("click");
    await flushPromises();
    expect(wrapper.find('[aria-labelledby="cron-launch-title"]').exists()).toBe(false);
    expect(requestURLs("/preview")[0].searchParams.get("rerun_of")).toBe("427");
    expect(mutation(rerunPath).payload).toEqual({ service_id: "service", service_version: 13 });
    expect(router.currentRoute.value.fullPath).toBe("/cron/runs/428");
  });

  it("starts immediately and reuses the idempotency key after a failed request", async () => {
    const startPath = "/api/v1/cron/jobs/backup-job/runs";
    handlers[startPath] = () => notice("cron_unavailable", 503);
    const { wrapper, router } = await openPage("/cron/jobs");
    await button(wrapper, "Run now").trigger("click");
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain(t("cron.unavailable"));
    expect(mutation(startPath).payload).toEqual({ service_id: "service", service_version: 13 });
    handlers[startPath] = () => Response.json(run, { status: 202 });
    await button(wrapper, "Run now").trigger("click");
    await flushPromises();
    expect(mutation(startPath, 1)).toEqual(mutation(startPath));
    expect(requestURLs("/preview")).toHaveLength(1);
    expect(router.currentRoute.value.fullPath).toBe("/cron/runs/427");
  });

  it("shows a blocked preview without submitting a run", async () => {
    handlers["/api/v1/cron/jobs/backup-job/preview"] = () => Response.json({ ...preview, can_start: false, block_reason: "previous_active", blocking_run_id: "427" });
    const { wrapper } = await openPage("/cron/jobs");
    await button(wrapper, "Run now").trigger("click");
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain(t("cron.launchBlocked"));
    expect(requestURLs("/api/v1/cron/jobs/backup-job/runs")).toHaveLength(0);
  });

  it("offers a fresh launch from a run without a snapshot", async () => {
    details = { ...details, run: { ...run, spec_summary: undefined } };
    handlers["/api/v1/cron/jobs/backup-job/runs"] = () => Response.json({ ...run, run_id: "428" }, { status: 202 });
    const { wrapper, router } = await openPage("/cron/runs/427");
    await button(wrapper, "Run now").trigger("click");
    await flushPromises();
    expect(requestURLs("/preview")[0].searchParams.has("rerun_of")).toBe(false);
    expect(router.currentRoute.value.fullPath).toBe("/cron/runs/428");
  });

  it.each([false, true])("requires a resolution reason and sends the live identity (removed: %s)", async (removed) => {
    const resolvePath = "/api/v1/cron/runs/427/resolve";
    details = { ...details, can_resolve: true, slot_held: true, service_removed: removed, current_service_version: removed ? undefined : 12 };
    handlers[resolvePath] = () => {
      details = { ...details, slot_held: false, can_resolve: false };
      return Response.json(run);
    };
    const { wrapper } = await openPage("/cron/runs/427");
    await button(wrapper, "Resolve lock").trigger("click");
    const modal = wrapper.get('[aria-labelledby="cron-resolve-title"]');
    expect(modal.text()).toContain(removed ? "Service removed" : "Current service version12");
    expect(modal.get("textarea").attributes("required")).toBeDefined();
    await modal.get("textarea").setValue("  ");
    await modal.trigger("submit");
    expect(requestURLs(resolvePath)).toHaveLength(0);
    expect(modal.get("button[type=submit]").attributes("disabled")).toBeDefined();
    await modal.get("textarea").setValue(" Verified that the job is idle. ");
    await modal.trigger("submit");
    await flushPromises();
    expect(mutation(resolvePath).payload).toEqual({
      service_id: "service", ...(removed ? {} : { service_version: 12 }),
      service_removed: removed, reason: "Verified that the job is idle.",
    });
    expect(requestURLs("/api/v1/cron/runs/427")).toHaveLength(2);
    expect(wrapper.find('[aria-labelledby="cron-resolve-title"]').exists()).toBe(false);
  });
});
