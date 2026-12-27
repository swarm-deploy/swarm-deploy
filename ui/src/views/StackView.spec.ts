import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { fetchAlerts, fetchDeployments, fetchStackResources, fetchStack, fetchStacks } from "../api/overview";
import { ApiError } from "../api/client";
import { fetchServices } from "../api/services";
import type { Alert, DeploymentSummary, ServiceInfo, StackView as Stack } from "../api/types";
import { useOverviewStore } from "../stores/overview";
import { i18n } from "../i18n";
import StackView from "./StackView.vue";

vi.mock("../api/overview", () => ({
  fetchStacks: vi.fn(),
  fetchStack: vi.fn(),
  fetchDeployments: vi.fn(),
  fetchAlerts: vi.fn(),
  fetchStackResources: vi.fn(),
  fetchStackDeploymentActivity: vi.fn(),
}));
vi.mock("../api/services", () => ({ fetchServices: vi.fn() }));

const stack: Stack = {
  name: "app",
  compose_file: "app.yaml",
  status: { synced: 2, out_of_synced: 1 },
  last_commit: "abcdef012345",
  last_deploy_at: "2026-10-10T10:00:00Z",
};
const service = (name: string, sync_status: ServiceInfo["sync_status"], owner = "app"): ServiceInfo => ({
  name,
  stack: owner,
  sync_status,
  type: "application",
  type_title: "Application",
  image: `registry.example/${name}:2`,
  image_version: "2",
});
const alert = (id: string, resourceType: Alert["resourceType"] = "stack", resourceId = "app", status: Alert["status"] = "open"): Alert => ({
  id,
  fingerprint: id,
  kind: "sync_failed",
  resourceType,
  resourceId,
  status,
  title: `Alert ${id}`,
  message: "Apply failed",
  occurrences: 1,
  openedAt: "2026-10-10T10:00:00Z",
  updatedAt: "2026-10-10T10:00:00Z",
  openEventId: "event",
  latestEventId: "event",
});
const deployment: DeploymentSummary = {
  id: "d1",
  stack: "app",
  commit: "abcdef",
  status: "failed",
  phase: "apply",
  latest_attempt_id: "attempt-d1",
  attempt_count: 1,
  apply_status: "failed",
  verification_status: "skipped",
  cleanup_status: "skipped",
  actual_state_status: "unknown",
  comparison_basis: "none",
  comparison_status: "unknown",
  started_at: "2026-10-10T10:00:00Z",
  diff_available: true,
  summary: { added: 0, changed: 0, removed: 0, redacted: 0 },
  resources: { services: 0, configs: 0, secrets: 0, networks: 0, volumes: 0 },
};

async function render(path = "/stacks/app") {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/stacks/:stack?", name: "stack-details", component: StackView },
      { path: "/services/:stack/:service", name: "service-details", component: { template: "<div />" } },
      { path: "/deployments", name: "deployments", component: { template: "<div />" } },
    ],
  });
  await router.push(path);
  const pinia = createPinia();
  const store = useOverviewStore(pinia);
  for (const action of ["openDeploymentDetailsModal", "openAlertDetailsModal", "openCommitDetailsModal", "openStackManifestModal"] as const) {
    vi.spyOn(store, action).mockImplementation(vi.fn());
  }
  const wrapper = mount(StackView, {
    global: {
      plugins: [pinia, router],
      stubs: {
        DeploymentActivityChart: {
          props: ["stack"],
          template: '<div class="deployment-activity-stub" :data-stack="stack" />',
        },
        SyncPauseModal: {
          props: ["open", "stack"],
          emits: ["close", "changed"],
          template: '<div v-if="open" class="sync-pause-stub" :data-stack="stack"><button type="button" @click="$emit(\'changed\')">Changed</button></div>',
        },
      },
    },
  });
  return { wrapper, router, store };
}

afterEach(() => { vi.unstubAllGlobals(); i18n.global.locale.value = "en"; });

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(fetchStack).mockResolvedValue({ name: stack.name, gitops: stack });
  vi.mocked(fetchServices).mockResolvedValue({
    services: [service("api", "Synced"), service("pending", "unknown"), service("worker", "OutOfSync")],
  });
  vi.mocked(fetchDeployments).mockResolvedValue({ deployments: [deployment] });
  vi.mocked(fetchAlerts).mockResolvedValue({
    alerts: [alert("own"), alert("other", "stack", "infra"), alert("node", "node"), alert("closed", "stack", "app", "resolved")],
  });
  vi.mocked(fetchStackResources).mockResolvedValue({
    networks: [
      { id: "net", name: "app_default", driver: "overlay", scope: "swarm", internal: false, attachable: false, ingress: false, managed: true, stack_name: "app" },
      { id: "foreign", name: "foreign", driver: "overlay", scope: "swarm", internal: false, attachable: false, ingress: false, managed: false },
    ],
    secrets: [{ id: "s1", name: "app_password" }],
    configs: [{ id: "c1", name: "app_config" }],
  });
});

describe("Stack Details", () => {
  it("refreshes the request identity after a conflict without resubmitting the decision", async () => {
    const pending: Stack = { ...stack, compose_file: "", deletion_id: "old", deletion_status: "pending" };
    vi.mocked(fetchStack).mockResolvedValueOnce({ name: "app", gitops: pending })
      .mockResolvedValueOnce({ name: "app", gitops: { ...pending, deletion_id: "new" } });
    const plan = { stack: "app", id: "old", status: "pending", resources: [], files: [], urls: [], blockers: [], fingerprint: "old-plan" };
    const fetchPlan = vi.fn().mockResolvedValueOnce(Response.json(plan))
      .mockResolvedValueOnce(Response.json({}, { status: 409 }))
      .mockResolvedValueOnce(Response.json({ ...plan, id: "new", fingerprint: "new-plan" }));
    vi.stubGlobal("fetch", fetchPlan);
    const { wrapper } = await render("/stacks/app?deletion=old");
    await flushPromises();
    const button = (key: string) => wrapper.findAll("footer button").find(b => b.text() === i18n.global.t(key))!;
    await button("deletion.title").trigger("click");
    await flushPromises();
    await button("deletion.refresh").trigger("click");
    await flushPromises();
    expect(fetchPlan).toHaveBeenLastCalledWith("/api/v1/stacks/app/deletion/new", undefined);
    expect(fetchPlan.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
    wrapper.unmount();
  });

  it("hides new pauses for a removed stack but keeps existing pauses accessible", async () => {
    for (const paused of [false, true]) {
      vi.mocked(fetchStack).mockResolvedValueOnce({ name: "app", gitops: {
        ...stack, deletion_id: "request", deletion_status: "pending", stack_pause_active: paused,
      } });
      const { wrapper } = await render();
      await flushPromises();
      const menu = wrapper.get(".app-action-menu-items").text();
      expect(menu).not.toContain(i18n.global.t("common.pauseSync"));
      expect(menu.includes(i18n.global.t("syncPause.resumeStack"))).toBe(paused);
      wrapper.unmount();
    }
  });

  it("shows managed and external services together and preserves details navigation", async () => {
    vi.mocked(fetchServices).mockResolvedValue({ services: [
      { ...service("api", "Synced"), managed: true },
      { ...service("external", "unknown"), managed: false },
    ] });
    const { wrapper, router } = await render();
    await flushPromises();
    const names = wrapper.findAll(".services-cell-name");
    expect(names.map((cell) => cell.get("strong").text())).toEqual(["api", "external"]);
    expect(names[0].find(".app-status-badge").exists()).toBe(false);
    expect(names[1].get(".app-status-badge").text()).toBe("External");
    await wrapper.findAll(".app-table-row--clickable")[1].trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/services/app/external");
    wrapper.unmount();
  });

  it("renders stack details with real API data and keeps primary actions", async () => {
    const { wrapper, store } = await render();
    await flushPromises();

    expect(wrapper.get("h2").text()).toBe("app");
    expect(fetchStack).toHaveBeenCalledWith("app");
    expect(fetchStacks).not.toHaveBeenCalled();
    expect(fetchServices).toHaveBeenCalledWith({ stack: "app" });
    expect(wrapper.get(".stack-state").text()).toContain("Out of sync 1");
    expect(wrapper.find(".stack-hero-icon").exists()).toBe(true);
    expect(wrapper.get(".stack-hero").text()).not.toContain("Compose:");
    expect(wrapper.findAll(".stack-hero-actions > *")).toHaveLength(2);
    expect(wrapper.get(".stack-compare-button").attributes("aria-label")).toBe("Compare state");
    expect(wrapper.get(".app-action-menu-trigger").attributes("aria-label")).toBe("Stack actions");
    expect(wrapper.get(".app-action-menu-items").text()).toContain(i18n.global.t("common.pauseSync"));
    expect(wrapper.get(".app-action-menu-items").text()).toContain(i18n.global.t("deletion.title"));
    expect(wrapper.find('[aria-label="Breadcrumb"]').exists()).toBe(false);
    expect(wrapper.get('[data-summary="health"] strong').text()).toBe("2 / 3");
    expect(wrapper.get('[data-summary="out-of-sync"] dd').text()).toBe("1");
    expect(["networks", "secrets", "configs"].map((key) => wrapper.get(`[data-summary="${key}"] strong`).text())).toEqual(["1 network", "1 secret", "1 config"]);
    expect(wrapper.findAll(".services-stack-table th").map((item) => item.text())).toEqual(["Name", "Version", "Type", "Status"]);
    expect(wrapper.find(".services-stack-table .deployment-icon").exists()).toBe(false);
    expect(wrapper.get(".services-cell-image").text()).toBe("2");
    expect(wrapper.get(".services-cell-image").attributes("title")).toBe("registry.example/api:2");
    expect(wrapper.findAll(".services-cell-sync-status .status").map((item) => item.text())).toEqual(["Synced", "unknown", "OutOfSync"]);
    expect(wrapper.get(".stack-services-panel h3").text()).toBe("Services");
    expect(wrapper.get(".deployment-activity-stub").attributes("data-stack")).toBe("app");
    expect(wrapper.get(".stack-services-panel").element.compareDocumentPosition(wrapper.get(".deployment-activity-stub").element) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(wrapper.get(".stack-deployments-panel h3 a").attributes("href")).toBe("/deployments?stack_name=app");
    expect(wrapper.text()).not.toContain("foreign");

    await wrapper.get('[aria-label="Open alert: Alert own"]').trigger("click");
    await wrapper.get('[aria-label="Open commit abcdef"]').trigger("click");
    await wrapper.get(".stack-compare-button").trigger("click");
    expect(store.openAlertDetailsModal).toHaveBeenCalledWith(expect.objectContaining({ id: "own" }));
    expect(store.openCommitDetailsModal).toHaveBeenCalledWith(stack.last_commit);
    expect(store.openStackManifestModal).toHaveBeenCalledWith("app", "app.yaml");

    await wrapper.get(".app-action-menu-items button").trigger("click");
    expect(wrapper.get(".sync-pause-stub").attributes("data-stack")).toBe("app");
    await wrapper.get(".sync-pause-stub button").trigger("click");
    await flushPromises();
    expect(fetchStack).toHaveBeenCalledTimes(2);
    wrapper.unmount();
  });

  it.each([
    [{ synced: 0, out_of_synced: 0 }, "Unknown"],
    [{ synced: 3, out_of_synced: 0 }, "Synced"],
    [{ synced: 3, out_of_synced: 2 }, "Out of sync 2"],
  ])("preserves aggregate synchronization for %j", async (status, label) => {
    vi.mocked(fetchStack).mockResolvedValue({ name: stack.name, gitops: { ...stack, status } });
    const { wrapper } = await render();
    await flushPromises();
    expect(wrapper.get(".stack-state").text()).toContain(label);
    expect(wrapper.get('[aria-label="Open failed deployment details"]').text()).toContain("Deploy failed");
    wrapper.unmount();
  });

  it("opens sync controls for the paused stack", async () => {
    vi.mocked(fetchStack).mockResolvedValue({ name: stack.name, gitops: { ...stack, stack_pause_active: true } });
    const { wrapper } = await render();
    await flushPromises();

    await wrapper.get(".app-action-menu-trigger").trigger("click");
    const resume = wrapper.get(".app-action-menu-items button");
    expect(resume.text()).toBe(i18n.global.t("syncPause.resumeStack"));
    await resume.trigger("click");
    expect(wrapper.get(".sync-pause-stub").attributes("data-stack")).toBe("app");
    wrapper.unmount();
  });

  it("shows loading, then a retriable API error", async () => {
    let reject!: (reason: Error) => void;
    vi.mocked(fetchStack).mockReturnValueOnce(new Promise((_, fail) => { reject = fail; }));
    const { wrapper } = await render();
    expect(wrapper.get(".stack-hero h2").text()).toBe("app");
    expect(wrapper.text()).toContain("Loading stack...");
    reject(new Error("offline"));
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain("offline");
    expect(wrapper.get(".stack-hero h2").text()).toBe("app");
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(wrapper.get("h2").text()).toBe("app");
    wrapper.unmount();
  });

  it.each(["/stacks/absent", "/stacks"])("handles unknown or missing stacks: %s", async (path) => {
    vi.mocked(fetchStack).mockRejectedValue(new ApiError("missing", 404));
    const { wrapper } = await render(path);
    await flushPromises();
    expect(wrapper.text()).toContain("Stack not found.");
    expect(wrapper.find(".stack-summary").exists()).toBe(false);
    wrapper.unmount();
  });

  it("renders honest empty and unavailable states", async () => {
    vi.mocked(fetchServices).mockResolvedValue({ services: [] });
    vi.mocked(fetchDeployments).mockResolvedValue({ deployments: [] });
    vi.mocked(fetchAlerts).mockRejectedValue(new Error("alerts offline"));
    vi.mocked(fetchStackResources).mockRejectedValue(new Error("resources offline"));
    const { wrapper } = await render();
    await flushPromises();
    expect(wrapper.text()).toContain("No services captured yet.");
    expect(wrapper.text()).toContain("No deployments yet.");
    expect(wrapper.text()).toContain("alerts offline");
    expect(wrapper.get('[data-summary="networks"]').text()).toBe("Networks: n/a");
    expect(wrapper.get('[data-summary="secrets"]').text()).toBe("Secrets: n/a");
    expect(wrapper.get('[data-summary="configs"]').text()).toBe("Configs: n/a");
    wrapper.unmount();
  });

  it("shows all services without a local search and opens a service with the keyboard", async () => {
    const { wrapper, router } = await render();
    await flushPromises();
    expect(wrapper.find('input[type="search"]').exists()).toBe(false);
    expect(wrapper.findAll(".services-stack-table tbody tr")).toHaveLength(3);
    await wrapper.get('[aria-label="Open details for worker"]').trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/services/app/worker");
    wrapper.unmount();
  });

  it("shows the latest four deployments as a timeline and isolates commit actions", async () => {
    vi.mocked(fetchDeployments).mockResolvedValue({
      deployments: [1, 5, 2, 4, 3].map((day) => ({
        ...deployment,
        id: `d${day}`,
        commit: `commit${day}`,
        started_at: `2026-10-0${day}T10:00:00Z`,
      })),
    });
    const { wrapper, store } = await render();
    await flushPromises();
    expect(fetchDeployments).toHaveBeenCalledWith({ stack: "app", limit: 4 });
    const rows = wrapper.findAll(".stack-deployment");
    expect(rows).toHaveLength(4);
    expect(rows.map((row) => row.get("button").attributes("aria-label"))).toEqual([
      "Open deployment commit commit5",
      "Open deployment commit commit4",
      "Open deployment commit commit3",
      "Open deployment commit commit2",
    ]);
    expect(rows[0].get(".stack-deployment-meta").text()).toContain("Commit commit");
    expect(rows[0].get(".stack-deployment-meta").text()).toContain("Phase apply");
    expect(rows[0].get(".stack-deployment-meta").text()).not.toContain("→");
    await rows[0].get("button").trigger("click");
    expect(store.openCommitDetailsModal).toHaveBeenCalledWith("commit5");
    expect(store.openDeploymentDetailsModal).not.toHaveBeenCalled();
    await rows[0].trigger("click");
    await rows[1].trigger("keydown", { key: "Enter" });
    await rows[2].trigger("keydown", { key: " " });
    expect(vi.mocked(store.openDeploymentDetailsModal).mock.calls).toEqual([["d5"], ["d4"], ["d3"]]);
    wrapper.unmount();
  });

  it("renders deployment states and summaries without requiring commits", async () => {
    vi.mocked(fetchDeployments).mockResolvedValue({ deployments: [
      { ...deployment, id: "ok", status: "succeeded", phase: "completed", commit: "", resources: { ...deployment.resources, services: 3 } },
      { ...deployment, id: "run", status: "running", commit: "", reason: "Applying services" },
      { ...deployment, id: "stop", status: "interrupted", commit: "" },
    ] });
    const { wrapper } = await render();
    await flushPromises();
    expect(wrapper.findAll(".stack-deployment-heading strong").map((item) => item.text())).toEqual([
      "Deploy completed", "Deploy started", "Deploy interrupted",
    ]);
    expect(wrapper.findAll(".stack-deployment .stack-commit-button")).toHaveLength(0);
    expect(wrapper.text()).toContain("3 services processed");
    wrapper.unmount();
  });

  it("hides the alerts panel when there are no active alerts", async () => {
    vi.mocked(fetchAlerts).mockResolvedValue({ alerts: [] });
    const { wrapper } = await render();
    await flushPromises();
    expect(wrapper.find('[aria-labelledby="stack-alerts-title"]').exists()).toBe(false);
    wrapper.unmount();
  });

  it("reloads when route parameters change and ignores an obsolete response", async () => {
    let resolve!: (value: Awaited<ReturnType<typeof fetchStack>>) => void;
    vi.mocked(fetchStack).mockReturnValueOnce(new Promise((done) => { resolve = done; }));
    const { wrapper, router } = await render();
    vi.mocked(fetchStack).mockResolvedValue({ name: "infra", gitops: stack });
    await router.push("/stacks/infra");
    await flushPromises();
    expect(wrapper.get("h2").text()).toBe("infra");
    resolve({ name: stack.name, gitops: stack });
    await flushPromises();
    expect(wrapper.get("h2").text()).toBe("infra");
    expect(fetchDeployments).toHaveBeenLastCalledWith({ stack: "infra", limit: 4 });
    expect(fetchStackResources).toHaveBeenLastCalledWith("infra");
    wrapper.unmount();
  });
});

it("renders catalog-only services and hides GitOps information and controls", async () => {
  vi.mocked(fetchStack).mockResolvedValue({ name: "app", gitops: null });
  const { wrapper } = await render();
  await flushPromises();
  expect(wrapper.get("h2").text()).toBe("app");
  expect(wrapper.findAll(".services-stack-table tbody tr")).toHaveLength(3);
  for (const selector of [".stack-state", ".stack-hero-metadata", ".stack-hero-actions", '[data-summary="health"]', '[data-summary="out-of-sync"]', ".sync-pause-stub"]) {
    expect(wrapper.find(selector).exists()).toBe(false);
  }
  expect(wrapper.find(".stack-deployments-panel").exists()).toBe(true);
  expect(wrapper.get('[data-summary="networks"]').text()).toContain("1 network");
  wrapper.unmount();
});

it.each(["en", "ru"] as const)("keeps service failures in the services panel and retries only services (%s)", async (locale) => {
  i18n.global.locale.value = locale;
  vi.mocked(fetchServices).mockRejectedValueOnce(new Error("catalog offline"));
  const { wrapper } = await render();
  await flushPromises();
  expect(wrapper.get(".stack-services-panel [role='alert']").text()).toContain("catalog offline");
  expect(wrapper.get(".stack-services-panel button").text()).toBe(locale === "ru" ? "Повторить" : "Retry");
  expect(wrapper.get('[data-summary="health"] strong').text()).toContain(locale === "ru" ? "н/д" : "n/a");
  expect(wrapper.get(".stack-hero h2").text()).toBe("app");
  expect(wrapper.find(".stack-deployments-panel").exists()).toBe(true);
  expect(wrapper.text()).not.toContain("Stack not found.");
  await wrapper.get(".stack-services-panel button").trigger("click");
  await flushPromises();
  expect(wrapper.findAll(".services-stack-table tbody tr")).toHaveLength(3);
  expect(fetchStack).toHaveBeenCalledTimes(1);
  expect(fetchServices).toHaveBeenCalledTimes(2);
  wrapper.unmount();
});

it("ignores a stale services retry after navigation", async () => {
  vi.mocked(fetchServices).mockRejectedValueOnce(new Error("offline"));
  const { wrapper, router } = await render();
  await flushPromises();
  let resolve!: (value: Awaited<ReturnType<typeof fetchServices>>) => void;
  vi.mocked(fetchServices).mockReturnValueOnce(new Promise((done) => { resolve = done; }));
  await wrapper.get(".stack-services-panel button").trigger("click");
  vi.mocked(fetchStack).mockResolvedValue({ name: "infra", gitops: null });
  vi.mocked(fetchServices).mockResolvedValue({ services: [service("database", "unknown", "infra")] });
  await router.push("/stacks/infra");
  await flushPromises();
  resolve({ services: [service("obsolete", "Synced")] });
  await flushPromises();
  expect(wrapper.get("h2").text()).toBe("infra");
  expect(wrapper.text()).toContain("database");
  expect(wrapper.text()).not.toContain("obsolete");
  wrapper.unmount();
});

it.each(["en", "ru"] as const)("resolves identity while services are still loading (%s)", async (locale) => {
  i18n.global.locale.value = locale;
  let resolve!: (value: Awaited<ReturnType<typeof fetchServices>>) => void;
  vi.mocked(fetchServices).mockReturnValueOnce(new Promise((done) => { resolve = done; }));
  const { wrapper } = await render();
  await flushPromises();
  expect(wrapper.get(".stack-hero h2").text()).toBe("app");
  expect(wrapper.get(".stack-services-panel [role='status']").text()).toBe(locale === "ru" ? "Загрузка сервисов..." : "Loading services...");
  expect(wrapper.find(".stack-hero-actions").exists()).toBe(true);
  resolve({ services: [] });
  await flushPromises();
  wrapper.unmount();
});
