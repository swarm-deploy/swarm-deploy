import { createPinia } from "pinia";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { ApiError } from "../api/client";
import { i18n } from "../i18n";
import NodeView from "./NodeView.vue";

const api = vi.hoisted(() => ({
  fetchClusterInfo: vi.fn(), fetchClusterJournalEvents: vi.fn(), fetchClusterJournalEvent: vi.fn(), fetchNode: vi.fn(),
  fetchNodeTopConsumers: vi.fn(), fetchSwarmServices: vi.fn(), fetchSwarmServiceTasks: vi.fn(), fetchSwarmTask: vi.fn(),
}));

vi.mock("../api/cluster", () => ({
  fetchClusterInfo: api.fetchClusterInfo, fetchClusterJournalEvents: api.fetchClusterJournalEvents,
  fetchClusterJournalEvent: api.fetchClusterJournalEvent,
  fetchNode: api.fetchNode, addNodeLabel: vi.fn(), updateNodeLabel: vi.fn(), deleteNodeLabel: vi.fn(),
}));
vi.mock("../api/resourceProfiles", () => ({ fetchNodeTopConsumers: api.fetchNodeTopConsumers }));
vi.mock("../api/services", () => ({
  fetchSwarmServices: api.fetchSwarmServices, fetchSwarmServiceTasks: api.fetchSwarmServiceTasks,
  fetchSwarmTask: api.fetchSwarmTask, fetchServices: vi.fn().mockResolvedValue({ services: [] }),
}));

const node = {
  id: "node-1", hostname: "worker-1", addr: "192.0.2.1", manager_status: "worker",
  status: "ready", availability: "active", engine_version: "29.1.5",
  platform_os: "linux", platform_architecture: "aarch64",
  cpu_nano: 2_000_000_000, memory_bytes: 4_000_000_000, labels: { zone: "east" },
};
const service = { id: "service-1", name: "api", full_name: "infra_api", stack: "infra" };
const journalEvent = {
  id: "event-1", node_id: "node-1", occurred_at: "2026-12-06T08:00:00Z", received_at: "2026-12-06T08:00:01Z",
  severity: "warning", severity_reason: "container_restarted", object_type: "container", action: "restart",
  actor_id: "container-1", actor_name: "api.1", stack_name: "infra", service_name: "infra_api", attributes: { reason: "restart" },
};

async function render(path = "/cluster/nodes/node-1") {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: "/cluster", name: "cluster", component: { template: "<div />" } },
    { path: "/cluster/nodes/:id", name: "node-details", component: NodeView },
    { path: "/services/:stack/:service", name: "service-details", component: { template: "<div />" } },
  ] });
  await router.push(path);
  const wrapper = mount({ template: "<RouterView />" }, { global: { plugins: [createPinia(), router] } });
  await flushPromises();
  return wrapper;
}

beforeEach(() => {
  vi.clearAllMocks();
  api.fetchNode.mockResolvedValue(node);
  api.fetchClusterInfo.mockResolvedValue({ journal_enabled: false });
  api.fetchSwarmServices.mockResolvedValue({ services: [service] });
  api.fetchSwarmServiceTasks.mockResolvedValue({ tasks: [
    { id: "task-here", node: "node-1", current_state: "running", created_at: "2026-12-06T08:00:00Z" },
    { id: "task-elsewhere", node: "node-2", current_state: "running", created_at: "2026-12-06T07:00:00Z" },
  ] });
  api.fetchNodeTopConsumers.mockResolvedValue({ headroom: null, containers: [] });
  api.fetchClusterJournalEvents.mockResolvedValue({ events: [] });
  api.fetchClusterJournalEvent.mockResolvedValue(journalEvent);
});

afterEach(() => { i18n.global.locale.value = "en"; });

it.each([
  { locale: "en" as const, osLabel: "OS" },
  { locale: "ru" as const, osLabel: "ОС" },
])("shows Docker platform in one OS row with $locale labels", async ({ locale, osLabel }) => {
  i18n.global.locale.value = locale;
  const wrapper = await render();
  const rows = wrapper.get('[aria-labelledby="node-metadata-title"]').findAll("tr");
  const osIndex = rows.findIndex((row) => row.get("th").text() === osLabel);
  expect(osIndex).toBeGreaterThan(-1);
  expect(rows[osIndex].get("td").text()).toBe("linux / aarch64");
  expect(rows[osIndex + 1].get("td").text()).toBe("Docker 29.1.5");
  wrapper.unmount();
});

it.each(["", undefined])("shows placeholders for unavailable platform values (%s)", async (value) => {
  api.fetchNode.mockResolvedValue({ ...node, platform_os: value, platform_architecture: value });
  const wrapper = await render();
  const rows = wrapper.get('[aria-labelledby="node-metadata-title"]').findAll("tr");
  expect(rows.find((row) => row.get("th").text() === "OS")?.get("td").text()).toBe(i18n.global.t("common.notApplicable"));
  wrapper.unmount();
});

it.each([
  { os: "linux", architecture: "", expected: "linux" },
  { os: "", architecture: "aarch64", expected: "aarch64" },
])("shows available platform data without an empty separator ($expected)", async ({ os, architecture, expected }) => {
  api.fetchNode.mockResolvedValue({ ...node, platform_os: os, platform_architecture: architecture });
  const wrapper = await render();
  const rows = wrapper.get('[aria-labelledby="node-metadata-title"]').findAll("tr");
  expect(rows.find((row) => row.get("th").text() === "OS")?.get("td").text()).toBe(expected);
  wrapper.unmount();
});

it("shows node details and tasks obtained through the filtered realtime service list", async () => {
  const wrapper = await render("/cluster/nodes/node-1?tab=tasks");
  expect(api.fetchNode).toHaveBeenCalledWith("node-1");
  expect(api.fetchSwarmServices).toHaveBeenCalledWith({ nodeIDs: ["node-1"] });
  expect(api.fetchSwarmServiceTasks).toHaveBeenCalledWith("service-1");
  expect(wrapper.text()).toContain("worker-1");
  expect(wrapper.find("#node-tasks-panel").text()).toContain("task-here");
  expect(wrapper.find("#node-tasks-panel").text()).not.toContain("task-elsewhere");
  expect(wrapper.findAll('.node-details-page > [role="tablist"] > [role="tab"]').map((tab) => tab.text())).toEqual(["Overview", "Tasks"]);
  wrapper.unmount();
});

it("opens the selected task from a click on its update time", async () => {
  api.fetchSwarmTask.mockResolvedValueOnce({
    id: "task-here", service_id: "service-1", node_id: "node-1", slot: 1,
    current_state: "running", desired_state: "running", container_id: "container-1",
    created_at: "2026-12-06T08:00:00Z", updated_at: "2026-12-06T08:01:00Z",
    image: "example/api:v1", environment: [],
  });
  const wrapper = await render("/cluster/nodes/node-1?tab=tasks");

  await wrapper.get("#node-tasks-panel time").trigger("click");
  await flushPromises();

  expect(api.fetchSwarmTask).toHaveBeenCalledExactlyOnceWith("task-here");
  expect(wrapper.get('[aria-labelledby="node-task-drawer-title"]').text()).toContain("task-here");
  wrapper.unmount();
});

it("follows the service link without opening the task", async () => {
  const wrapper = await render("/cluster/nodes/node-1?tab=tasks");

  await wrapper.get('#node-tasks-panel a[href="/services/infra/api"]').trigger("click");
  await flushPromises();

  expect(wrapper.vm.$route.path).toBe("/services/infra/api");
  expect(api.fetchSwarmTask).not.toHaveBeenCalled();
  wrapper.unmount();
});

it("shows the journal tab and Russian labels when journal is configured", async () => {
  i18n.global.locale.value = "ru";
  api.fetchClusterInfo.mockResolvedValue({ journal_enabled: true });
  api.fetchNodeTopConsumers.mockResolvedValue({ headroom: {
    total_cpu: 2, free_cpu: 0.75, total_mem_mb: 4000, free_mem_mb: 1024,
  }, containers: [] });
  const wrapper = await render();
  expect(wrapper.findAll('.node-details-page > [role="tablist"] > [role="tab"]').map((tab) => tab.text())).toEqual(["Обзор", "Задачи", "Хранилище", "События"]);
  expect(api.fetchClusterJournalEvents).toHaveBeenCalledWith(expect.objectContaining({ nodeIDs: ["node-1"] }));
  expect(api.fetchNodeTopConsumers).toHaveBeenCalledWith("node-1");
  const resourcesSection = wrapper.get('[aria-labelledby="node-resources-title"]');
  const resources = resourcesSection.text();
  const resourceRows = resourcesSection.findAll("tr");
  expect(resourceRows[2].get("td").text()).toBe("0,750 CPU");
  expect(resourceRows[3].get("td").text()).toBe("1,00 ГБ");
  expect(resources).not.toContain("Доступные ресурсы по данным Node Journal");
  const hints = resourcesSection.findAll(".app-info-popover-trigger");
  expect(hints.map((hint) => hint.attributes("aria-label"))).toEqual(["Доступно CPU", "Доступно ОЗУ"]);
  await hints[0].trigger("click");
  expect(resourcesSection.get("#node-available-cpu-tooltip").text()).toBe("Доступные ресурсы по данным Node Journal с учётом резервирования.");
  await hints[0].trigger("click");
  await hints[1].trigger("click");
  expect(resourcesSection.get("#node-available-ram-tooltip").text()).toBe("Доступные ресурсы по данным Node Journal с учётом резервирования.");
  expect(wrapper.find("#node-usage-title").exists()).toBe(false);
  expect(wrapper.find("#node-tasks-preview-title").exists()).toBe(false);
  expect(wrapper.get("#node-events-preview-title").text()).toBe("Важные события");
  wrapper.unmount();
});

it("shows important event severities and opens the shared details drawer", async () => {
  api.fetchClusterInfo.mockResolvedValue({ journal_enabled: true });
  api.fetchClusterJournalEvents.mockResolvedValue({ events: [journalEvent] });
  const wrapper = await render();

  expect(api.fetchClusterJournalEvents).toHaveBeenCalledWith(expect.objectContaining({
    nodeIDs: ["node-1"], minimumSeverity: "warning", limit: 3,
  }));
  expect(wrapper.get("#node-events-preview-title").text()).toBe("Important events");
  expect(wrapper.get(".node-preview-event .node-event-severity-badge").text()).toBe("Warning");
  expect(wrapper.find(".node-preview-event-severity .node-event-severity-badge").exists()).toBe(true);
  expect(wrapper.get(".node-preview-event").text()).toContain("container restart");
  await wrapper.get(".node-preview-event").trigger("click");
  await flushPromises();

  expect(api.fetchClusterJournalEvent).toHaveBeenCalledWith("event-1");
  expect(wrapper.get(".node-event-details-drawer").text()).toContain("restart");
  expect(wrapper.get(".node-event-details-drawer").text()).toContain("worker-1");
  wrapper.unmount();
});

it("uses node snapshot capacity when Node Journal is disabled", async () => {
  const wrapper = await render();
  const resourcesSection = wrapper.get('[aria-labelledby="node-resources-title"]');
  const resources = resourcesSection.text();
  const resourceRows = resourcesSection.findAll("tr");
  expect(resourceRows[2].get("td").text()).toBe("2.00 CPU");
  expect(resourceRows[3].get("td").text()).toBe("3.73 GB");
  expect(resources).not.toContain("showing total capacity from the node snapshot");
  const hints = resourcesSection.findAll(".app-info-popover-trigger");
  await hints[0].trigger("click");
  expect(resourcesSection.get("#node-available-cpu-tooltip").text()).toBe("Node Journal is unavailable; showing total capacity from the node snapshot.");
  await hints[1].trigger("click");
  expect(resourcesSection.get("#node-available-ram-tooltip").text()).toBe("Node Journal is unavailable; showing total capacity from the node snapshot.");
  expect(api.fetchNodeTopConsumers).not.toHaveBeenCalled();
  wrapper.unmount();
});

it("uses node snapshot capacity when Node Journal cannot provide headroom", async () => {
  api.fetchClusterInfo.mockResolvedValue({ journal_enabled: true });
  api.fetchNodeTopConsumers.mockRejectedValue(new Error("unavailable"));
  const wrapper = await render();
  expect(wrapper.get('[aria-labelledby="node-resources-title"]').findAll("tr")[2].get("td").text()).toBe("2.00 CPU");
  wrapper.unmount();
});

it("shows a missing node without loading related data", async () => {
  api.fetchNode.mockRejectedValue(new ApiError("missing", 404));
  const wrapper = await render();
  expect(wrapper.text()).toContain("Node not found.");
  expect(api.fetchSwarmServices).not.toHaveBeenCalled();
  wrapper.unmount();
});
