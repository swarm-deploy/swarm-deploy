import { flushPromises, mount, RouterLinkStub } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";

import * as assistantApi from "../../api/assistant";
import type { Alert, AlertFinding } from "../../api/types";
import { i18n } from "../../i18n";
import { useAssistantStore } from "../../stores/assistant";
import { useOverviewStore } from "../../stores/overview";
import AssistantDrawer from "../assistant/AssistantDrawer.vue";
import AlertDetailsModal from "./AlertDetailsModal.vue";

vi.hoisted(() => {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: vi.fn().mockReturnValue({ matches: false, addEventListener: vi.fn() }),
  });
});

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
  });
  afterEach(() => {
    i18n.global.locale.value = "en";
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it("focuses the title and restores the opener on Escape", async () => {
    const opener = document.createElement("button");
    document.body.append(opener);
    const store = useOverviewStore();
    const wrapper = mount(AlertDetailsModal, {
      attachTo: document.body, global: { plugins: [testRouter()], stubs: { RouterLink: RouterLinkStub } },
    });
    try {
      opener.focus();
      store.openAlertDetailsModal(alert);
      await flushPromises();
      expect(document.activeElement).toBe(wrapper.get('[role="dialog"] h2').element);
      await wrapper.get("h2").trigger("keydown", { key: "Escape" });
      expect(store.alertDetailsModalOpen).toBe(false);
      expect(document.activeElement).toBe(opener);
    } finally {
      wrapper.unmount();
      opener.remove();
    }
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

  it.each(["resolved", "open"] as const)("omits Events from alert chat follow-ups (status %s)", async (status) => {
    const id = "550e8400-e29b-41d4-a716-446655440000";
    const { router, wrapper } = mountAlert({ id, status });
    router.addRoute({ name: "events", path: "/events", component: { template: "<div />" } });
    await router.push({ name: "events", query: { alert_id: id } });
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValueOnce({
      status: "in_progress", conversation_id: "chat-1", request_id: "request", poll_after_ms: 100,
    }).mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    const drawer = mount(AssistantDrawer, { global: { plugins: [router] } });
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    await wrapper.get(".alert-details-actions button").trigger("click");
    await flushPromises();
    expect(send.mock.calls[0]?.[0].context).toEqual([{ type: "alert", params: { alert_id: id } }]);
    const composerChip = ".assistant-chat-form .assistant-context-chip";
    expect(drawer.find(composerChip).exists()).toBe(false);

    await vi.advanceTimersByTimeAsync(100);
    expect(drawer.get(".assistant-chat-message-user .assistant-context-chip").text()).toContain(id);
    expect(drawer.find(composerChip).exists()).toBe(false);
    await drawer.get(".assistant-chat-form textarea").setValue("What next?");
    await drawer.get(".assistant-chat-form").trigger("submit");
    await flushPromises();
    expect(send.mock.lastCall?.[0]).toMatchObject({ conversation_id: "chat-1", message: "What next?" });
    expect(send.mock.lastCall?.[0]).not.toHaveProperty("context");

    await router.push("/events?assistant=chats");
    await flushPromises();
    expect(drawer.get(".assistant-history-form .assistant-context-chip").text()).toBe("Events");
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue({
      id: "stored", title: "Previous investigation", created_at: "", updated_at: "",
      read_only: false, unread: false, incident_investigation: true,
      messages: [{ role: "user", sequence: 0, content: "Investigate", context: [{ type: "alert", params: { alert_id: id } }] }],
    });
    await router.push("/events?assistant=stored");
    await flushPromises();
    expect(drawer.get(".assistant-chat-message-user .assistant-context-chip").text()).toContain(id);
    expect(drawer.find(composerChip).exists()).toBe(false);
    await router.push("/events?assistant=new");
    await flushPromises();
    expect(drawer.get(composerChip).text()).toBe("Events");
    drawer.unmount();
    wrapper.unmount();
  });

  it.each([
    ["en", "open", "Investigate with assistant", "Investigate this alert.", "Investigation"],
    ["en", "resolved", "Create postmortem", "Investigate this alert and create a postmortem.", "Postmortem"],
    ["ru", "open", "Расследовать с ассистентом", "Расследуй этот алерт.", "Расследование"],
    ["ru", "resolved", "Создать postmortem", "Расследуй этот алерт и создай postmortem.", "Postmortem"],
  ] as const)("opens a new chat with an attached alert (%s, %s)", async (locale, status, label, prompt, title) => {
    i18n.global.locale.value = locale;
    const id = "550e8400-e29b-41d4-a716-446655440000";
    const { router, store, wrapper } = mountAlert({ id, status });
    const send = vi.spyOn(useAssistantStore(), "sendMessage").mockResolvedValue();
    await router.push({ query: { alert_id: id, assistant: "previous" } });

    const action = wrapper.get(".alert-details-actions button");
    expect(action.text()).toBe(label);
    await action.trigger("click");
    await flushPromises();

    expect(router.currentRoute.value.query).toEqual({ assistant: "new" });
    expect(send.mock.calls).toEqual([[prompt, [{ type: "alert", params: { alert_id: id } }], `${title} · ${id}`]]);
    expect(store.alertDetailsModalOpen).toBe(false);
    wrapper.unmount();
  });
});
