import { flushPromises, mount, RouterLinkStub } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";

import * as assistantAPI from "../../api/assistant";
import type { Alert, AlertFinding, AssistantPostmortem } from "../../api/types";
import { i18n } from "../../i18n";
import { useAssistantStore } from "../../stores/assistant";
import { useOverviewStore } from "../../stores/overview";
import AlertDetailsModal from "./AlertDetailsModal.vue";

vi.hoisted(() => {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: vi.fn().mockReturnValue({ matches: false, addEventListener: vi.fn() }),
  });
});

vi.mock("../../api/assistant", () => ({
  generateAssistantPostmortem: vi.fn(),
  getAssistantPostmortem: vi.fn(),
  searchAssistantPostmortems: vi.fn(),
}));

const openedAt = "2026-10-10T10:00:00Z";
const updatedAt = "2026-10-10T10:05:00Z";

const alert: Alert = {
  id: "alert", fingerprint: "sync_failed:stack:app", kind: "sync_failed", resourceType: "stack",
  resourceId: "app", status: "open", title: "Synchronization failed",
  message: "update service api: rpc error: image not found", errorCode: "apply_failed",
  occurrences: 3, openedAt, updatedAt, openEventId: "one", latestEventId: "three",
};

const imageFinding: AlertFinding = {
  code: "image_not_found", summary: "No such image: api:1", detectedAt: openedAt,
};

const savedPostmortem: AssistantPostmortem = {
  id: "postmortem-1", source_chat_id: "chat-1", title: "Synchronization incident", summary: "Sync failed",
  resources: [{ stack: "app", service: "" }], impact: "Deployment delayed", timeline: [], root_cause: "Git unavailable",
  resolution: "Git access recovered", corrective_actions: [],
  references: { alert_ids: [alert.id], deployment_ids: [] }, markdown: "# Synchronization incident",
  created_at: openedAt, updated_at: updatedAt,
};

function testRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/", component: { template: "<div />" } }],
  });
}

function mountAlert(overrides: Partial<Alert> = {}) {
  const store = useOverviewStore();
  const router = testRouter();
  store.openAlertDetailsModal({ ...alert, ...overrides });
  const wrapper = mount(AlertDetailsModal, {
    global: { plugins: [router], stubs: { RouterLink: RouterLinkStub } },
  });
  return { router, store, wrapper };
}

describe("Alert details modal", () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    vi.mocked(assistantAPI.searchAssistantPostmortems).mockResolvedValue({ postmortems: [] });
    vi.mocked(assistantAPI.getAssistantPostmortem).mockResolvedValue(savedPostmortem);
    vi.mocked(assistantAPI.generateAssistantPostmortem).mockResolvedValue(savedPostmortem);
  });
  afterEach(() => {
    i18n.global.locale.value = "en";
    vi.restoreAllMocks();
  });

  it("shows the open incident and offers an assistant investigation", () => {
    const { wrapper } = mountAlert({ findings: [] });

    expect(wrapper.get(".app-status-badge--error").text()).toBe("Active");
    expect(wrapper.text()).toContain("3 occurrences");
    expect(wrapper.get(".alert-details-diagnostic").text()).toBe(alert.message);
    expect(wrapper.get(".alert-details-metadata code").text()).toBe("apply_failed");
    expect(wrapper.get("footer time").attributes("datetime")).toBe(updatedAt);
    expect(wrapper.find(".alert-details-resolution").exists()).toBe(false);
    expect(wrapper.find("details").exists()).toBe(false);
    expect(wrapper.get(".alert-details-actions button").text()).toBe("Investigate with assistant");
    expect(wrapper.text()).not.toContain("View deployment");
    expect(wrapper.text()).not.toContain("Commit");
    wrapper.unmount();
  });

  it.each([
    ["Swarm node is not ready", "Swarm node reconnected", "Узел Swarm не готов к работе", "Узел Swarm снова подключён"],
    ["Swarm node is not ready: worker-2", "Swarm node reconnected via eth1",
      "Swarm node is not ready: worker-2", "Swarm node reconnected via eth1"],
  ])("presents the recorded node diagnostic and recovery: %s", (message, recovery, expectedMessage, expectedRecovery) => {
    i18n.global.locale.value = "ru";
    const { wrapper } = mountAlert({
      kind: "node_disconnected", resourceType: "node", resourceId: "worker-2", title: "Node disconnected",
      message, status: "resolved", resolution: { reason: "recovered", message: recovery, eventId: "four" },
    });
    expect(wrapper.get(".alert-details-diagnostic").text()).toBe(expectedMessage);
    expect(wrapper.get(".alert-details-resolution p").text()).toBe(expectedRecovery);
    wrapper.unmount();
  });

  it("shows the recorded resolution and keeps a single finding collapsed", () => {
    const { wrapper } = mountAlert({
      status: "resolved",
      resolvedAt: updatedAt,
      resolution: { reason: "recovered", message: "Sync completed on the next attempt", eventId: "four" },
      findings: [imageFinding],
    });

    expect(wrapper.get(".app-status-badge--success").text()).toBe("Resolved");
    expect(wrapper.get(".alert-details-resolution h4").text()).toBe("Recovered successfully");
    expect(wrapper.get(".alert-details-resolution p").text()).toBe("Sync completed on the next attempt");
    expect(wrapper.get(".alert-details-resolution time").attributes("datetime")).toBe(updatedAt);
    expect(wrapper.get(".alert-details-metadata").text()).toContain("Resolved");
    expect(wrapper.get("details").attributes("open")).toBeUndefined();
    expect(wrapper.get("summary").text()).toMatch(/Findings\s+1/);
    wrapper.unmount();
  });

  it("localizes a known finding without losing the placement constraint or unknown causes", () => {
    i18n.global.locale.value = "ru";
    const placement = "no suitable node (placement constraint: node.labels.region == east)";
    const other = "Plugin-specific diagnostic for api";
    const { wrapper } = mountAlert({
      status: "resolved",
      resolution: { reason: "resource_removed", message: "Stack app removed from configuration", eventId: "four" },
      findings: [
        { code: "no_suitable_node", summary: placement, detectedAt: openedAt },
        { code: "future_code", summary: other, detectedAt: updatedAt },
      ],
    });

    expect(wrapper.get(".alert-details-heading h3").text()).toBe("Сбой синхронизации");
    expect(wrapper.get(".app-status-badge").text()).toBe("Закрыто");
    expect(wrapper.get(".alert-details-resolution h4").text()).toBe("Ресурс удалён");
    expect(wrapper.get(".alert-details-resolution p").text()).toBe("Stack app removed from configuration");
    const findings = wrapper.get(".alert-details-findings");
    expect(findings.findAll("li strong").map((item) => item.text())).toEqual(["Нет подходящего узла", other]);
    expect(findings.get(".alert-details-finding-summary").text()).toBe(placement);
    expect(findings.findAll("li code").map((item) => item.text())).toEqual(["no_suitable_node", "future_code"]);
    wrapper.unmount();
  });

  it("keeps multiple findings separate from the alert code and resets disclosure on reopen", async () => {
    const findings = [imageFinding, { code: "another_cause", summary: "Another diagnostic cause", detectedAt: updatedAt }];
    const { store, wrapper } = mountAlert({ findings });
    const disclosure = wrapper.get<HTMLDetailsElement>("details");

    expect(disclosure.element.open).toBe(false);
    expect(disclosure.get("summary").text()).toMatch(/Findings\s+2/);
    expect(disclosure.findAll("li strong").map((item) => item.text())).toEqual(["Image not found", findings[1].summary]);
    expect(disclosure.get(".alert-details-finding-summary").text()).toBe(imageFinding.summary);
    expect(disclosure.findAll("li code").map((item) => item.text())).toEqual(findings.map(({ code }) => code));
    expect(wrapper.get(".alert-details-metadata code").text()).toBe("apply_failed");

    disclosure.element.open = true;
    store.closeAlertDetailsModal();
    await nextTick();
    store.openAlertDetailsModal({ ...alert, findings });
    await nextTick();
    expect(wrapper.get<HTMLDetailsElement>("details").element.open).toBe(false);
    wrapper.unmount();
  });

  it("uses the existing stack, commit and deployment destinations", async () => {
    const details = { ...alert, resourceId: "app/name", deploymentId: "deployment", commit: "abcdef012345" };
    const { store, wrapper } = mountAlert(details);
    const openDeployment = vi.spyOn(store, "openDeploymentDetailsModal").mockResolvedValue();
    const openCommit = vi.spyOn(store, "openCommitDetailsModal").mockResolvedValue();

    const links = wrapper.findAllComponents(RouterLinkStub);
    expect(links.map((link) => link.props("to"))).toEqual([
      { name: "stack-details", params: { stack: "app/name" } },
      { name: "stack-details", params: { stack: "app/name" } },
    ]);
    await wrapper.get(".alert-details-metadata button").trigger("click");
    expect(openCommit).toHaveBeenCalledWith("abcdef012345");
    expect(store.alertDetailsModalOpen).toBe(false);

    store.openAlertDetailsModal(details);
    await nextTick();
    const deploymentButton = wrapper.findAll("footer button").find((button) => button.text().includes("View deployment"));
    expect(deploymentButton).toBeDefined();
    await deploymentButton!.trigger("click");
    expect(openDeployment).toHaveBeenCalledWith("deployment");
    expect(store.alertDetailsModalOpen).toBe(false);
    wrapper.unmount();
  });

  it("links a service resource and displays resource removal as its resolution", async () => {
    const { store, wrapper } = mountAlert({
      kind: "service_drift", resourceType: "service", resourceId: "app/api", status: "resolved",
      resolution: { reason: "resource_removed", message: "Service removed from desired configuration", eventId: "four" },
    });

    expect(wrapper.get(".alert-details-resolution h4").text()).toBe("Resource removed");
    expect(wrapper.get(".alert-details-resolution p").text()).toBe("Service removed from desired configuration");
    const link = wrapper.getComponent(RouterLinkStub);
    expect(link.props("to")).toEqual({ name: "service-details", params: { stack: "app", service: "api" } });
    await link.trigger("click");
    expect(store.alertDetailsModalOpen).toBe(false);
    wrapper.unmount();
  });

  it("investigates an active alert in a new assistant chat without generating a postmortem", async () => {
    const { store, wrapper } = mountAlert();
    const assistantStore = useAssistantStore();
    const send = vi.spyOn(assistantStore, "sendMessage").mockImplementation(async (message) => {
      assistantStore.conversationID = "chat-1";
      assistantStore.pushMessage("user", message);
    });

    await wrapper.get(".alert-details-actions button").trigger("click");
    await flushPromises();

    expect(send).toHaveBeenCalledWith(expect.stringContaining(alert.id));
    expect(assistantAPI.generateAssistantPostmortem).not.toHaveBeenCalled();
    expect(store.alertDetailsModalOpen).toBe(false);
    wrapper.unmount();
  });

  it("investigates a resolved alert, generates a postmortem, and opens it", async () => {
    const { router, store, wrapper } = mountAlert({ status: "resolved", resolvedAt: updatedAt });
    await flushPromises();
    const assistantStore = useAssistantStore();
    vi.spyOn(assistantStore, "sendMessage").mockImplementation(async (message) => {
      assistantStore.conversationID = "chat-1";
      assistantStore.pushMessage("user", message);
    });
    vi.spyOn(assistantStore, "refreshChat").mockResolvedValue(true);

    expect(wrapper.get(".alert-details-actions button").text()).toBe("Create postmortem");
    await wrapper.get(".alert-details-actions button").trigger("click");
    await flushPromises();

    expect(assistantAPI.generateAssistantPostmortem).toHaveBeenCalledWith("chat-1");
    expect(store.alertDetailsModalOpen).toBe(false);
    expect(router.currentRoute.value.query).toEqual({ assistant: "chat-1", artifact: "postmortem-1" });
    wrapper.unmount();
  });

  it("opens an existing postmortem for the alert instead of creating another chat", async () => {
    vi.mocked(assistantAPI.searchAssistantPostmortems).mockResolvedValue({ postmortems: [{
      id: savedPostmortem.id, source_chat_id: savedPostmortem.source_chat_id, title: savedPostmortem.title,
      summary: savedPostmortem.summary, resources: savedPostmortem.resources,
      created_at: savedPostmortem.created_at, updated_at: savedPostmortem.updated_at,
    }] });
    const { router, wrapper } = mountAlert({ status: "resolved", resolvedAt: updatedAt });
    await flushPromises();
    const send = vi.spyOn(useAssistantStore(), "sendMessage");

    expect(wrapper.get(".alert-details-actions button").text()).toBe("Open postmortem");
    await wrapper.get(".alert-details-actions button").trigger("click");
    await flushPromises();

    expect(send).not.toHaveBeenCalled();
    expect(assistantAPI.generateAssistantPostmortem).not.toHaveBeenCalled();
    expect(router.currentRoute.value.query).toEqual({ assistant: "chat-1", artifact: "postmortem-1" });
    wrapper.unmount();
  });
});
