import { createPinia } from "pinia";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { fetchDeployment, fetchDeploymentInitJobLogs, fetchDeploymentTimeline } from "../api/overview";
import type { DeploymentTimelineResponse } from "../api/types";
import { fetchClusterJournalEvent } from "../api/cluster";
import { i18n } from "../i18n";
import { deployment, journalEvents } from "../mocks/deploymentPage";
import { useOverviewStore } from "../stores/overview";
import DeploymentView from "./DeploymentView.vue";

vi.hoisted(() => { window.matchMedia = () => ({ matches: false }) as MediaQueryList; });

vi.mock("../api/overview", async importOriginal => ({
  ...await importOriginal<typeof import("../api/overview")>(),
  fetchDeployment: vi.fn(), fetchDeploymentTimeline: vi.fn(), fetchDeploymentInitJobLogs: vi.fn(),
  fetchGitCommit: vi.fn().mockResolvedValue({ commit: "commit" }),
}));

vi.mock("../api/cluster", () => ({ fetchClusterJournalEvent: vi.fn() }));

const timeline: DeploymentTimelineResponse = {
  events: [{
    id: "attempt-start", occurred_at: "2026-12-09T07:08:02Z", kind: "attempt_started",
    severity: "info", title: "Deployment attempt started", attempt_id: "attempt-2", attempt_number: 2,
    target_services: ["api", "worker"], skipped_services: ["cron"],
  }, {
    id: "apply-finished", occurred_at: "2026-12-09T07:08:50Z", kind: "stage_finished",
    severity: "info", title: "Deployment stage succeeded", attempt_id: "attempt-2",
    stage: "apply", stage_status: "succeeded",
  }, {
    id: "verification-started", occurred_at: "2026-12-09T07:08:50Z", kind: "stage_started",
    severity: "info", title: "Deployment stage started", attempt_id: "attempt-2",
    stage: "verification", stage_status: "running",
  }, {
    id: "event-1", journal_event_id: journalEvents[2].id, occurred_at: "2026-12-09T07:09:00Z", kind: "task_rejected",
    severity: "error", title: "Task rejected", attempt_id: "attempt-2",
    node_id: "node-id", node_name: "worker-long-name", service_name: "checklist_api",
    task_id: "task-id", runtime_action: "reject", object_type: "task",
  }, {
    id: "other-attempt", journal_event_id: journalEvents[1].id, occurred_at: "2026-12-09T07:04:20Z", kind: "task_started",
    severity: "info", title: "Task started", attempt_id: "attempt-1",
    node_id: "old-node", service_name: "checklist_api", runtime_action: "start", object_type: "task",
  }],
  completeness: { commit_resolved: true, journal_available: true, journal_truncated: false,
    correlation_incomplete: false, omitted_events: 0, truncated: false },
};
async function render() {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: "/deployments", name: "deployments", component: { template: "<div/>" } },
    { path: "/deployments/:id", name: "deployment-details", component: DeploymentView },
    { path: "/stacks/:stack", name: "stack-details", component: { template: "<div/>" } },
  ] });
  await router.push("/deployments/deployment-id");
  const pinia = createPinia();
  const wrapper = mount({ template: "<RouterView/>" }, { global: { plugins: [router, pinia] } });
  await flushPromises();
  return { wrapper, router, overview: useOverviewStore(pinia) };
}

describe("deployment page", () => {
  afterEach(() => { i18n.global.locale.value = "en"; });
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(fetchDeployment).mockResolvedValue({ ...deployment, id: "deployment-id" });
    vi.mocked(fetchDeploymentTimeline).mockResolvedValue(timeline);
    vi.mocked(fetchDeploymentInitJobLogs).mockResolvedValue("original <script> log");
    vi.mocked(fetchClusterJournalEvent).mockResolvedValue({ ...journalEvents[2], node_id: "node-id", attributes: { state_new: "rejected" } });
  });

  it("loads actual deployment and correlated journal evidence; scopes logs and changes attempts", async () => {
    const { wrapper, overview } = await render();
    expect(fetchDeployment).toHaveBeenCalledWith("deployment-id");
    expect(fetchDeploymentTimeline).toHaveBeenCalledWith("deployment-id");
    expect(wrapper.findAll('[data-kind="journal"]')).toHaveLength(1);
    expect(wrapper.get('[data-kind="journal"] .timeline-source').text()).toBe("Node Journal");
    expect(wrapper.get('[data-kind="journal"] .timeline-resource').text()).toContain("worker-long-name");
    expect(wrapper.findAll('[data-kind="stage"]')).toHaveLength(2);
    expect(wrapper.get('[data-kind="attempt-start"]').text()).toContain("Targets: api, worker");
    expect(wrapper.get('[data-kind="attempt-start"]').text()).toContain("Skipped: cron");
    expect(wrapper.get(".timeline-record--error").text()).toContain("task-id");
    expect(fetchDeploymentInitJobLogs).not.toHaveBeenCalled();
    await wrapper.get('[data-kind="job-end"] button').trigger("click");
    await flushPromises();
    expect(fetchDeploymentInitJobLogs).toHaveBeenCalledWith("deployment-id", "attempt-2", 1);
    expect(wrapper.get(".attempt-log pre").text()).toContain("original <script> log");
    expect(wrapper.find(".attempt-log script").exists()).toBe(false);
    await wrapper.get(".carousel-older").trigger("click");
    expect(wrapper.get('[data-kind="journal"]').text()).toContain("old-node");
    expect(wrapper.find(".attempt-log").exists()).toBe(false);
    await wrapper.get('[data-kind="job-end"] button').trigger("click");
    await flushPromises();
    expect(fetchDeploymentInitJobLogs).toHaveBeenLastCalledWith("deployment-id", "attempt-1", 1);
    const openCommit = vi.spyOn(overview, "openCommitDetailsModal").mockResolvedValue();
    await wrapper.get(".heading-commit").trigger("click");
    expect(openCommit).toHaveBeenCalledWith(deployment.commit);
    wrapper.unmount();
  });

  it.each([
    { locale: "en" as const, title: "Task rejected", stage: "Init Job" },
    { locale: "ru" as const, title: "Задача отклонена", stage: "Init Job" },
  ])("uses the original Node Journal drawer and localized title ($locale)", async ({ locale, title, stage }) => {
    i18n.global.locale.value = locale;
    const { wrapper } = await render();
    expect(wrapper.get('[data-kind="journal"] .timeline-action').text()).toBe(title);
    expect(wrapper.find(".heading-divider").exists()).toBe(false);
    expect(wrapper.get(".execution-plan-list").text()).toContain(stage);
    await wrapper.get(".attempt-event-open").trigger("click");
    await flushPromises();
    expect(fetchClusterJournalEvent).toHaveBeenCalledExactlyOnceWith(journalEvents[2].id);
    expect(wrapper.get(".node-event-details-body").text()).toContain("worker-long-name");
    expect(wrapper.get(".node-event-details-body").text()).toContain("rejected");
    expect(wrapper.get(".node-event-details-body").text()).not.toContain(i18n.global.t("deploymentMock.correlationCaveat"));
    wrapper.unmount();
  });

  it("keeps a planned init job visible before an execution result exists", async () => {
    vi.mocked(fetchDeployment).mockResolvedValue({
      ...deployment, attempts: deployment.attempts.map(attempt => ({ ...attempt, init_jobs: [] })),
    });
    const { wrapper } = await render();
    expect(wrapper.findAll(".execution-plan-step")).toHaveLength(4);
    expect(wrapper.get(".execution-plan-list").text()).toContain("Init Job");
    expect(wrapper.get(".execution-plan-list").text()).toContain("Planned");
    expect(wrapper.find('[data-kind="job-end"]').exists()).toBe(false);
    wrapper.unmount();
  });

  it("shows current and future swarm-deploy intent while an attempt is running", async () => {
    const running = {
      ...deployment.attempts[1],
      status: "running" as const,
      phase: "apply" as const,
      apply_status: "running" as const,
      verification_status: "pending" as const,
      cleanup_status: "pending" as const,
      finished_at: undefined,
      duration_ms: undefined,
      init_jobs: [],
    };
    vi.mocked(fetchDeployment).mockResolvedValue({
      ...deployment,
      status: "running",
      phase: "apply",
      apply_status: "running",
      verification_status: "pending",
      cleanup_status: "pending",
      finished_at: undefined,
      duration_ms: undefined,
      attempts: [running],
      latest_attempt_id: running.id,
      attempt_count: 1,
    });
    const { wrapper } = await render();
    expect(wrapper.findAll(".execution-plan-step").map(step => step.text())).toEqual([
      "Init Job: migrate-dbapiPlanned",
      "ApplyApply services: api, workerRunning",
      "VerificationWait for the selected services to convergePending",
      "CleanupRemove obsolete services if they are foundPending",
    ]);
    wrapper.unmount();
  });

  it("keeps lifecycle visible on journal failure and can retry", async () => {
    vi.mocked(fetchDeploymentTimeline).mockRejectedValueOnce(new Error("journal unavailable"));
    const { wrapper } = await render();
    expect(wrapper.get('[role="alert"]').text()).toContain("journal unavailable");
    expect(wrapper.findAll('[data-kind="job-end"]')).toHaveLength(1);
    await wrapper.get('[role="alert"] button').trigger("click");
    await flushPromises();
    expect(wrapper.findAll('[data-kind="journal"]')).toHaveLength(1);
    wrapper.unmount();
  });

  it("retries failed details and handles historical deployments without attempts", async () => {
    vi.mocked(fetchDeployment).mockRejectedValueOnce(new Error("temporarily unavailable"))
      .mockResolvedValueOnce({ ...deployment, attempts: [], attempt_count: 0 });
    const { wrapper } = await render();
    expect(wrapper.get('[role="alert"]').text()).toContain("temporarily unavailable");
    await wrapper.get('[role="alert"] button').trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("No deployment attempts were recorded");
    await wrapper.get("#attempt-v2-configuration-tab").trigger("click");
    expect(wrapper.get(".attempt-yaml").text()).toContain("services:");
    wrapper.unmount();
  });

  it("shows log loading, retries an error and distinguishes empty output", async () => {
    let reject!: (cause: Error) => void;
    vi.mocked(fetchDeploymentInitJobLogs).mockImplementationOnce(() => new Promise((_, fail) => { reject = fail; }))
      .mockResolvedValueOnce("");
    const { wrapper } = await render();
    await wrapper.get('[data-kind="job-end"] button').trigger("click");
    expect(wrapper.get(".attempt-log").text()).toContain("Loading logs");
    reject(new Error("temporary log error"));
    await flushPromises();
    expect(wrapper.get(".attempt-log").text()).toContain("temporary log error");
    await wrapper.get(".attempt-log [role='alert'] button").trigger("click");
    await flushPromises();
    expect(wrapper.get(".attempt-log").text()).toContain("Log output is empty");
    wrapper.unmount();
  });

  it("shows partial evidence without suggesting no activity occurred", async () => {
    vi.mocked(fetchDeploymentTimeline).mockResolvedValue({
      events: [], completeness: { ...timeline.completeness, journal_available: false },
    });
    const { wrapper } = await render();
    expect(wrapper.text()).toContain("Node Journal evidence is incomplete");
    expect(wrapper.text()).not.toContain("No matching journal entries");
    expect(wrapper.findAll('[data-kind="job-end"]')).toHaveLength(1);
    wrapper.unmount();
  });

  it("keeps a historical attempt and the configuration tab when refreshing", async () => {
    const { wrapper } = await render();
    await wrapper.get(".carousel-older").trigger("click");
    await wrapper.get("#attempt-v2-configuration-tab").trigger("click");
    await wrapper.get(".attempt-header button.app-button").trigger("click");
    await flushPromises();
    expect(fetchDeployment).toHaveBeenCalledTimes(2);
    expect(wrapper.get("#attempt-v2-configuration-tab").attributes("aria-selected")).toBe("true");
    await wrapper.get("#attempt-v2-attempts-tab").trigger("click");
    expect(wrapper.get(".execution-timeline").attributes("aria-label")).toBe("Timeline · attempt #1");
    wrapper.unmount();
  });

  it("distinguishes an initial snapshot and missing configuration from a diff", async () => {
    vi.mocked(fetchDeployment).mockResolvedValue({
      ...deployment, comparison_basis: "none", configuration_yaml: undefined,
      services: [{ name: "api", image: "image:1", replicas: "" }],
    });
    const { wrapper } = await render();
    await wrapper.get("#attempt-v2-changes-tab").trigger("click");
    expect(wrapper.text()).toContain("First recorded desired-state snapshot");
    expect(wrapper.get("#attempt-v2-changes-panel table").text()).toContain("image:1");
    expect(wrapper.find(".attempt-resource").exists()).toBe(false);
    await wrapper.get("#attempt-v2-configuration-tab").trigger("click");
    expect(wrapper.find(".attempt-yaml").exists()).toBe(false);
    wrapper.unmount();
  });

  it("does not overwrite a new route with a stale response", async () => {
    let finish!: (value: typeof deployment) => void;
    vi.mocked(fetchDeployment).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
    const { wrapper, router } = await render();
    await router.push("/deployments/second");
    await flushPromises();
    finish({ ...deployment, id: "stale", stack: "stale-stack" });
    await flushPromises();
    expect(wrapper.get(".attempt-header").text()).not.toContain("stale-stack");
    expect(fetchDeployment).toHaveBeenLastCalledWith("second");
    wrapper.unmount();
  });
});
