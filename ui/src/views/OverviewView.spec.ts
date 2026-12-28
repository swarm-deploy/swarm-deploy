import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { ApiError } from "../api/client";
import type { StackView, SyncInfo } from "../api/types";
import OverviewView from "./OverviewView.vue";
import { fetchDeployments, fetchEvent, fetchEvents } from "../api/overview";

const store = vi.hoisted(() => ({
  syncInfo: null as SyncInfo | null, services: [] as Array<{ stack: string }>, stacks: [] as StackView[], loading: false, loadingError: "",
  loadOverview: vi.fn().mockResolvedValue(undefined),
  syncPending: false, triggerManualSync: vi.fn().mockResolvedValue(undefined),
  openCommitDetailsModal: vi.fn(), openDeploymentDetailsModal: vi.fn(), openStackManifestModal: vi.fn(), openAlertDetailsModal: vi.fn(),
}));
vi.mock("../stores/overview", () => ({ useOverviewStore: () => store }));
vi.mock("../api/overview", () => ({
  fetchDeployments: vi.fn(),
  fetchEvent: vi.fn(),
  fetchEvents: vi.fn(),
  fetchAlerts: vi.fn().mockResolvedValue({ alerts: [] }),
  fetchRecommendations: vi.fn().mockResolvedValue({ recommendations: [] }),
}));

describe("Latest deployments", () => {
  beforeEach(() => vi.clearAllMocks());

  it("shows recent deployment statuses and comparison availability", async () => {
    vi.mocked(fetchDeployments).mockResolvedValue({ deployments: ["running", "succeeded", "failed", "interrupted"].map((status, i) => ({
      id: String(i), stack: i === 0 ? "a-very-long-stack-name-that-needs-truncation" : "app", commit: "abc123", status: status as "running" | "succeeded" | "failed" | "interrupted",
		latest_attempt_id: `attempt-${i}`, attempt_count: 1,
      phase: "apply", apply_status: "running", verification_status: "pending", cleanup_status: "pending",
      actual_state_status: "unknown", comparison_basis: i === 0 ? "none" : "successful_baseline", comparison_status: i === 0 ? "unknown" : "known",
      started_at: "2026-10-10T10:00:00Z", diff_available: i !== 3,
      summary: i === 2 ? { added: 0, changed: 0, removed: 0, redacted: 0 } : { added: 1, changed: 2, removed: 3, redacted: 0 },
      resources: { services: 0, configs: 0, secrets: 0, networks: 0, volumes: 0 },
    })) });
    const wrapper = mount(OverviewView, { global: { stubs: { RouterLink: { template: "<a><slot /></a>" } } } });
    await flushPromises();

    expect(fetchDeployments).toHaveBeenCalledWith({ limit: 4 });
    expect(fetchEvents).not.toHaveBeenCalled();
    for (const status of ["running", "succeeded", "failed", "interrupted"]) {
      expect(wrapper.find(`[aria-label^="Deployment ${status}."]`).exists()).toBe(true);
    }
    expect(wrapper.findAll(".overview-deployment-stack")).toHaveLength(4);
    expect(wrapper.findAll(".overview-deployment-row")).toHaveLength(4);
    expect(wrapper.findAll(".overview-deployment-row")[0].attributes("title")).toBeUndefined();
    expect(wrapper.findAll(".overview-deployment-details")[0].attributes("title")).toBe("Initial snapshot");
    expect(wrapper.findAll(".overview-deployment-details")[2].attributes("title")).toBe("No configuration changes");
    expect(wrapper.findAll(".overview-deployment-details")[3].attributes("title")).toBe("Changes unavailable");
    expect(wrapper.find(".overview-deployment-status").exists()).toBe(false);
    expect(wrapper.find(".overview-summary-secondary").exists()).toBe(false);

    await wrapper.findAll(".overview-deployment-details")[0].trigger("click");
    expect(store.openDeploymentDetailsModal).toHaveBeenCalledWith("0");
    expect(store.openCommitDetailsModal).not.toHaveBeenCalled();

    await wrapper.findAll(".overview-summary-sha-badge")[0].trigger("click");
    expect(store.openCommitDetailsModal).toHaveBeenCalledWith("abc123");
    expect(store.openDeploymentDetailsModal).toHaveBeenCalledTimes(1);
    wrapper.unmount();
  });
});

describe("Overview stack navigation", () => {
  it("uses a full-card native link and keeps Compare and Commit independent", async () => {
    const stackName = "infra-production-long-monitoring-stack";
    store.stacks = [{ name: stackName, compose_file: "app.yaml", status: { synced: 1, out_of_synced: 0 }, last_commit: "abcdef123" }];
    store.services = [{ stack: stackName }, { stack: stackName }];
    vi.mocked(fetchDeployments).mockResolvedValue({ deployments: [] });
    const router = createRouter({ history: createMemoryHistory(), routes: [
      { path: "/overview", component: OverviewView },
      { path: "/stacks/:stack", name: "stack-details", component: { template: "<div />" } },
      { path: "/deployments", component: { template: "<div />" } },
      { path: "/events", component: { template: "<div />" } },
      { path: "/recommendations", component: { template: "<div />" } },
    ] });
    await router.push("/overview");
    const wrapper = mount(OverviewView, { global: { plugins: [router] } });
    await flushPromises();
    const card = wrapper.get(".overview-stack-card");
    const link = card.get("a.stack-card-link");
    expect(link.attributes("href")).toBe(`/stacks/${stackName}`);
    expect(link.attributes("tabindex")).not.toBe("-1");
    expect(card.get(".overview-stack-card-title").attributes("title")).toBe(stackName);
    expect(card.get(".overview-stack-card-summary").text()).toContain("Synced");
    expect(card.get(".overview-stack-services-count").text()).toBe("2 services");
    const actions = card.findAll(".overview-stack-card-action");
    expect(actions).toHaveLength(2);
    expect(actions[0].attributes("aria-label")).toBe("Compare state");
    expect(actions[0].attributes("data-tooltip")).toBe("Compare state");
    expect(actions[1].attributes("aria-label")).toBe("Pause sync");
    expect(actions[1].attributes("data-tooltip")).toBe("Pause sync");
    expect(actions.every((action) => action.find("svg[aria-hidden='true']").exists())).toBe(true);
    expect(actions[0].text()).toBe("Compare");
    expect(actions[1].text()).toBe("Pause");
    await actions[0].trigger("click");
    await card.get(".overview-stack-commit-badge").trigger("click");
    await flushPromises();
    expect(store.openStackManifestModal).toHaveBeenCalledWith(stackName, "app.yaml");
    expect(store.openCommitDetailsModal).toHaveBeenCalledWith("abcdef123");
    expect(router.currentRoute.value.path).toBe("/overview");
    await link.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe(`/stacks/${stackName}`);
    wrapper.unmount();
    store.stacks = [];
    store.services = [];
  });

  it("opens the held stack's actions without following the card link", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("matchMedia", () => ({ matches: true }));
    vi.mocked(fetchDeployments).mockResolvedValue({ deployments: [] });
    store.stacks = [
      { name: "api", compose_file: "api.yaml", status: { synced: 1, out_of_synced: 0 }, last_commit: "abc123" },
      { name: "worker", compose_file: "worker.yaml", status: { synced: 1, out_of_synced: 0 }, stack_pause_active: true },
    ];
    const wrapper = mount(OverviewView, { attachTo: document.body, global: { stubs: { RouterLink: { template: "<a><slot /></a>" } } } });
    try {
      await flushPromises();
      const worker = wrapper.findAll("a.stack-card-link").find(link => link.text() === "worker")!;
      await worker.trigger("touchstart", { touches: [{ clientX: 10, clientY: 20 }] });
      await vi.advanceTimersByTimeAsync(500);
      const release = new Event("touchend", { cancelable: true, bubbles: true });
      worker.element.dispatchEvent(release);
      expect(release.defaultPrevented).toBe(true);
      const sheet = document.querySelector('[role="dialog"][aria-labelledby="stack-actions-title"]')!;
      expect(sheet.querySelector("h2")?.textContent).toBe("worker");
      expect(document.activeElement).toBe(sheet);
      expect(sheet.textContent).toContain("Resume stack sync");
      expect(sheet.textContent).not.toContain("Open commit");
      [...sheet.querySelectorAll("button")].find(button => button.textContent?.trim() === "Compare state")!.click();
      await flushPromises();
      expect(store.openStackManifestModal).toHaveBeenLastCalledWith("worker", "worker.yaml");
      expect(document.querySelector('[role="dialog"][aria-labelledby="stack-actions-title"]')).toBeNull();
    } finally {
      wrapper.unmount();
      store.stacks = [];
      vi.unstubAllGlobals();
      vi.useRealTimers();
    }
  });

  it("shows the resume action for a stack-level sync pause", async () => {
    store.stacks = [{ name: "app", compose_file: "app.yaml", status: { synced: 1, out_of_synced: 0 }, stack_pause_active: true }];
    vi.mocked(fetchDeployments).mockResolvedValue({ deployments: [] });
    const router = createRouter({ history: createMemoryHistory(), routes: [
      { path: "/overview", component: OverviewView },
      { path: "/stacks/:stack", name: "stack-details", component: { template: "<div />" } },
      { path: "/deployments", component: { template: "<div />" } },
      { path: "/events", component: { template: "<div />" } },
      { path: "/recommendations", component: { template: "<div />" } },
    ] });
    await router.push("/overview");
    const wrapper = mount(OverviewView, { global: { plugins: [router] } });
    await flushPromises();

    const syncAction = wrapper.get(".overview-stack-card-action:last-child");
    expect(syncAction.attributes("aria-label")).toBe("Resume stack sync");
    expect(syncAction.attributes("data-tooltip")).toBe("Resume stack sync");
    expect(syncAction.text()).toBe("Resume");
    expect(syncAction.get("path").attributes("d")).toBe("m10 8 6 4-6 4Z");
    wrapper.unmount();
    store.stacks = [];
  });
});

describe("GitOps status bar", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    store.syncInfo = null;
    store.stacks = [];
    store.loadingError = "";
    store.syncPending = false;
    vi.mocked(fetchDeployments).mockResolvedValue({ deployments: [] });
  });

  it("renders present sections, opens webhook and commit details, and owns Sync now", async () => {
    store.syncInfo = {
      last_poll: { at: "2026-11-04T13:57:43Z", result: "no_change", error: "" },
      last_webhook: {
        event_id: "c0e8a2f1-1234-4567-890a-123456789abc",
        at: "2026-11-04T13:42:07Z",
        queued: true,
      },
      last_revision: "6b220e1234567890abcdef1234567890abcdef12",
    };
    vi.mocked(fetchEvent).mockResolvedValue({
      id: "c0e8a2f1-1234-4567-890a-123456789abc",
      type: "WebhookReceived",
      severity: "info",
      category: "sync",
      created_at: "2026-11-04T13:42:07Z",
      message: "Webhook received",
      details: { queued: "true" },
    });
    const wrapper = mount(OverviewView, { global: { stubs: { RouterLink: { template: "<a><slot /></a>" } } } });
    await flushPromises();

    expect(wrapper.text()).toContain("Last poll:");
    expect(wrapper.text()).toContain("Last webhook:");
    expect(wrapper.text()).toContain("Last revision:");
    expect(wrapper.findAll(".overview-sync-separator")).toHaveLength(2);
    expect(wrapper.get(".overview-sync-indicator--success").text()).toBe("✓");
    expect(wrapper.findAll(".overview-sync-label")).toHaveLength(3);
    expect(wrapper.find(".overview-sync-panel strong").exists()).toBe(false);
    expect(wrapper.get(".overview-sync-button").element.parentElement).toBe(wrapper.get(".overview-sync-row").element);
    expect(wrapper.get(".overview-sync-button").element.parentElement).not.toBe(wrapper.get(".overview-sync-panel").element);

    await wrapper.get(".overview-webhook-details").trigger("click");
    expect(fetchEvent).toHaveBeenCalledWith("c0e8a2f1-1234-4567-890a-123456789abc");
    await flushPromises();
    expect(wrapper.get('[aria-label="Event metadata"]').text()).toContain("WebhookReceived");
    expect(wrapper.get(".overview-event-details").text()).toContain("Queued");
    expect(wrapper.get(".overview-event-details").text()).toContain("true");

    await wrapper.get(".overview-sync-commit-badge").trigger("click");
    expect(store.openCommitDetailsModal).toHaveBeenCalledWith("6b220e1234567890abcdef1234567890abcdef12");
    expect(wrapper.get(".overview-sync-commit-badge").find("svg").exists()).toBe(false);

    await wrapper.get(".overview-sync-button").trigger("click");
    expect(store.triggerManualSync).toHaveBeenCalledOnce();
    wrapper.unmount();
  });

  it("shows empty present objects and hides absent sections with their separators", async () => {
    store.syncInfo = { last_webhook: {} };
    const wrapper = mount(OverviewView, { global: { stubs: { RouterLink: { template: "<a><slot /></a>" } } } });
    await flushPromises();

    expect(wrapper.text()).not.toContain("Last poll:");
    expect(wrapper.get(".overview-sync-item").text()).toContain("Last webhook:");
    expect(wrapper.get(".overview-sync-item").text()).toContain("—");
    expect(wrapper.text()).not.toContain("Last revision:");
    expect(wrapper.find(".overview-sync-separator").exists()).toBe(false);
    wrapper.unmount();
  });

  it("explains a webhook event removed by retention", async () => {
    store.syncInfo = {
      last_webhook: {
        event_id: "c0e8a2f1-1234-4567-890a-123456789abc",
        at: "2026-11-04T13:42:07Z",
        queued: false,
      },
    };
    vi.mocked(fetchEvent).mockRejectedValue(new ApiError("event not found", 404));
    const wrapper = mount(OverviewView, { global: { stubs: { RouterLink: { template: "<a><slot /></a>" } } } });
    await flushPromises();

    expect(wrapper.get(".overview-sync-indicator--warning").attributes("title")).toBe("Received but not queued");
    await wrapper.get(".overview-webhook-details").trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("removed by event history retention");
    wrapper.unmount();
  });
});
