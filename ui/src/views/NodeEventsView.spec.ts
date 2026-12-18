import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { fetchClusterJournalEvent, fetchClusterJournalEvents } from "../api/cluster";
import { fetchServices } from "../api/services";
import type { ClusterJournalEvent, NodeInfo, ServiceInfo } from "../api/types";
import { i18n } from "../i18n";
import NodeEventsView from "./NodeEventsView.vue";

const { route, replace } = vi.hoisted(() => ({
  route: { query: { tab: "events" } as Record<string, string> },
  replace: vi.fn().mockResolvedValue(undefined),
}));

vi.mock("../api/cluster", () => ({
  fetchClusterJournalEvents: vi.fn(),
  fetchClusterJournalEvent: vi.fn(),
}));
vi.mock("../api/services", () => ({ fetchServices: vi.fn() }));
vi.mock("vue-router", () => ({
  useRoute: () => route,
  useRouter: () => ({ replace }),
}));

const event: ClusterJournalEvent = {
  id: "9a0bb7bb-8878-4a43-8735-d97abb45b1a3",
  producer_id: "8f13b83a-e76c-4af0-9df5-c720db4b47ea",
  node_id: "node-1",
  sequence: 42,
  occurred_at: "2026-12-04T17:42:18Z",
  received_at: "2026-12-04T17:42:19Z",
  source: "docker_events",
  scope: "local",
  object_type: "container",
  action: "die",
  actor_id: "container-1",
  actor_name: "postgres.1",
  stack_name: "infra",
  service_name: "infra_postgres",
  task_id: "task-1",
  task_name: "postgres.1.task",
  container_id: "container-1",
  image: "postgres:16.4",
  exit_code: 137,
  attributes: { reason: "oom_killed" },
  severity: "error",
  severity_reason: "container_exit_non_zero",
  classifier: "docker-events/v1",
};

const serviceEvent: ClusterJournalEvent = {
  ...event,
  scope: "swarm",
  object_type: "service",
  action: "update",
  actor_id: "service-1",
  actor_name: "prod_api",
  stack_name: "",
  service_name: "prod_api",
  task_id: "",
  task_name: "",
  container_id: "",
  image: "",
  exit_code: undefined,
  attributes: {
    image_old: "registry.example/api:1",
    image_new: "registry.example/api:2",
    update_state_old: "updating",
    update_state_new: "paused",
  },
  severity_reason: "service_update_paused",
  classifier: "docker-events/v2",
};

const nodes: NodeInfo[] = [{
  id: "node-1",
  hostname: "worker-1",
  status: "ready",
  availability: "active",
  manager_status: "worker",
  engine_version: "29.8.1",
  platform_os: "linux",
  platform_architecture: "x86_64",
  addr: "192.0.2.10",
  cpu_nano: 2_000_000_000,
  memory_bytes: 4_000_000_000,
}];

function catalogService(stack: string, name: string): ServiceInfo {
  return { stack, name, sync_status: "Synced", type: "application", type_title: "Application",
    image: "example:1", image_version: "1" };
}

describe("NodeEventsView", () => {
  afterEach(() => { i18n.global.locale.value = "en"; });

  beforeEach(() => {
    route.query = { tab: "events" };
    replace.mockClear();
    vi.mocked(fetchClusterJournalEvents).mockReset();
    vi.mocked(fetchClusterJournalEvent).mockReset();
    vi.mocked(fetchServices).mockReset();
    vi.mocked(fetchClusterJournalEvents).mockResolvedValue({ events: [event] });
    vi.mocked(fetchClusterJournalEvent).mockResolvedValue(event);
    vi.mocked(fetchServices).mockResolvedValue({ services: [] });
  });

  it("uses the shared filters and table with search limited to stack and service filters", async () => {
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    expect(wrapper.findAll(".app-select")).toHaveLength(6);
    expect(wrapper.findAll('input[type="search"]')).toHaveLength(2);
    expect(wrapper.get(".node-events-table thead").text()).toContain("Node");
    expect(wrapper.text()).toContain("worker-1");
    expect(wrapper.text()).toContain("container die");
    expect(wrapper.text()).toContain("infra / postgres");
    expect(wrapper.text()).not.toContain("infra / infra_postgres");
    expect(wrapper.text()).toContain("Container exited with a non-zero code");
    expect(fetchClusterJournalEvents).toHaveBeenCalledWith(expect.objectContaining({ limit: 100 }));
    wrapper.unmount();
  });

  it("uses the recorded node name, current hostname or actor ID in the object column", async () => {
    const reboot = {
      ...serviceEvent, object_type: "node", action: "rebooted", severity_reason: "node_rebooted",
      source: "procfs", scope: "local", actor_id: "node-1", actor_name: "", service_name: "", attributes: {},
    };
    vi.mocked(fetchClusterJournalEvents).mockResolvedValue({ events: [
      reboot,
      { ...reboot, id: "disconnect", source: "docker_events", scope: "swarm", action: "disconnected",
        severity_reason: "node_disconnected", actor_name: "previous-name" },
      { ...reboot, id: "old", node_id: "node-2", actor_id: "node-2" },
      { ...reboot, id: "daemon", object_type: "daemon", action: "restarted", severity_reason: "daemon_restarted",
        actor_id: "engine-1" },
    ] });
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    const objects = wrapper.findAll(".node-event-object");
    expect(objects.map((cell) => cell.text())).toEqual(["worker-1", "previous-name", "node-2", "engine-1"]);
    expect(objects[0].attributes("title")).toBe("node-1");
    wrapper.unmount();
  });

  it.each([
    ["en", ["Docker image pulled", "Docker image deleted", "Docker image tag removed", "Docker image tagged",
      "Docker images pruned", "Container health check started", "Signal sent to container", "Unclassified event",
      "Node rebooted", "Docker daemon restarted", "Docker daemon configuration reloaded"]],
    ["ru", ["Docker-образ загружен", "Образ удалён", "Тег образа удалён", "Образу присвоен тег",
      "Выполнена очистка образов", "Проверка здоровья контейнера запущена", "Контейнеру отправлен сигнал",
      "Событие не классифицировано", "Перезагрузка ноды", "Перезапуск процесса Docker",
      "Конфигурация Docker перечитана"]],
  ] as const)("renders classified journal events in %s and preserves historical unclassified events", async (locale, descriptions) => {
    i18n.global.locale.value = locale;
    const cases = [
      ["image", "pull", "image_pulled"],
      ["image", "delete", "image_deleted"],
      ["image", "untag", "image_untagged"],
      ["image", "tag", "image_tagged"],
      ["image", "prune", "image_pruned"],
      ["container", "health_status", "container_health_running"],
      ["container", "kill", "container_signal_sent"],
      ["image", "delete", "unclassified_event"],
      ["node", "rebooted", "node_rebooted"],
      ["daemon", "restarted", "daemon_restarted"],
      ["daemon", "reload", "daemon_reloaded"],
    ];
    vi.mocked(fetchClusterJournalEvents).mockResolvedValue({
      events: cases.map(([object_type, action, severity_reason], index) => ({
        ...event, id: `event-${index}`, object_type, action, severity_reason, severity: "info",
        source: action === "rebooted" || action === "restarted" ? "procfs" : "docker_events",
        classifier: severity_reason === "unclassified_event" ? "docker-events/v2" : "docker-events/v4",
      })),
    });
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();
    expect(wrapper.findAll(".node-event-summary").map((cell) => cell.text())).toEqual([...descriptions]);
    wrapper.unmount();
  });

  it.each([
    ["en", "Search stacks", "Search services", "No matching services"],
    ["ru", "Поиск стеков", "Поиск сервисов", "Подходящих сервисов нет"],
  ] as const)("searches stack and service filter options in %s", async (locale, stackSearchLabel, serviceSearchLabel, emptyMessage) => {
    i18n.global.locale.value = locale;
    vi.mocked(fetchServices).mockResolvedValue({
      services: [catalogService("prod", "api"), catalogService("prod", "worker"), catalogService("stage", "api")],
    });
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    const stackSelect = wrapper.findAll(".app-select")[4];
    const serviceSelect = wrapper.findAll(".app-select")[5];
    const stackSearch = stackSelect.get<HTMLInputElement>('input[type="search"]');
    const serviceSearch = serviceSelect.get<HTMLInputElement>('input[type="search"]');
    expect(stackSearch.attributes("aria-label")).toBe(stackSearchLabel);
    expect(stackSearch.attributes("placeholder")).toBe(stackSearchLabel);
    expect(serviceSearch.attributes("aria-label")).toBe(serviceSearchLabel);
    expect(serviceSearch.attributes("placeholder")).toBe(serviceSearchLabel);

    const initialRequests = vi.mocked(fetchClusterJournalEvents).mock.calls.length;
    (stackSelect.element as HTMLDetailsElement).open = true;
    await stackSelect.trigger("toggle");
    await stackSearch.setValue("PRO");
    const stackOptions = stackSelect.findAll("button.app-select-option");
    expect(stackOptions.slice(1).map((option) => option.text())).toEqual(["prod"]);
    expect(fetchClusterJournalEvents).toHaveBeenCalledTimes(initialRequests);
    await stackOptions[1].trigger("click");
    await flushPromises();

    const filteredRequests = vi.mocked(fetchClusterJournalEvents).mock.calls.length;
    (serviceSelect.element as HTMLDetailsElement).open = true;
    await serviceSelect.trigger("toggle");
    await serviceSearch.setValue("missing");
    expect(serviceSelect.get(".app-select-empty").text()).toBe(emptyMessage);
    expect(serviceSelect.findAll("button.app-select-option")).toHaveLength(1);
    await serviceSearch.setValue("API");
    const serviceOptions = serviceSelect.findAll("button.app-select-option");
    expect(serviceOptions.slice(1).map((option) => option.text())).toEqual(["api"]);
    expect(fetchClusterJournalEvents).toHaveBeenCalledTimes(filteredRequests);
    await serviceOptions[1].trigger("click");
    await flushPromises();

    expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({
      stackNames: ["prod"], serviceNames: ["prod_api"],
    }));
    expect(serviceSearch.element.value).toBe("");
    wrapper.unmount();
  });

  it.each(["service", "node"])("offers the %s object filter and sends it to the journal API", async (objectType) => {
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    const objectTypeSelect = wrapper.findAll(".app-select")[3];
    const serviceOption = objectTypeSelect.findAll("button.app-select-option")
      .find((option) => option.text() === objectType);
    expect(serviceOption).toBeDefined();

    await serviceOption!.trigger("click");
    await flushPromises();

    expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({ objectTypes: [objectType] }));
    expect(replace).toHaveBeenLastCalledWith({ query: { tab: "events", journal_type: objectType } });
    wrapper.unmount();
  });

  it.each([
    ["en", "Service update paused", "Previous image", "New update state"],
    ["ru", "Обновление сервиса приостановлено", "Предыдущий образ", "Новое состояние обновления"],
  ] as const)("presents service rollout events in %s", async (locale, summary, imageLabel, stateLabel) => {
    i18n.global.locale.value = locale;
    vi.mocked(fetchClusterJournalEvents).mockResolvedValue({ events: [serviceEvent] });
    vi.mocked(fetchClusterJournalEvent).mockResolvedValue(serviceEvent);
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    expect(wrapper.get(".node-event-summary").text()).toBe(summary);
    await wrapper.get(".node-events-row").trigger("click");
    await flushPromises();

    const drawer = wrapper.get(".app-drawer-panel");
    expect(drawer.text()).toContain(imageLabel);
    expect(drawer.text()).toContain(stateLabel);
    expect(drawer.text()).toContain("registry.example/api:1");
    expect(drawer.text()).toContain("paused");
    wrapper.unmount();
  });

  it.each([
    ["en", ["Swarm node disconnected", "Swarm node connected", "Swarm node removed"], "Previous status", "New status"],
    ["ru", ["Swarm-нода отключилась", "Swarm-нода подключилась", "Swarm-нода удалена"], "Предыдущий статус", "Новый статус"],
  ] as const)("presents node connectivity and removal in %s", async (locale, summaries, previousLabel, statusLabel) => {
    i18n.global.locale.value = locale;
    const events = ["disconnected", "connected", "removed"].map((action, index): ClusterJournalEvent => ({
      ...event, id: `node-event-${index}`, scope: "swarm", object_type: "node", action,
      actor_id: "node-1", actor_name: "worker-1", stack_name: "", service_name: "",
      task_id: "", task_name: "", container_id: "", image: "", exit_code: undefined,
      severity: index === 0 ? "error" : "info", severity_reason: `node_${action}`,
      attributes: index === 2 ? {} : { previous_status: index === 0 ? "ready" : "down", status: index === 0 ? "down" : "ready" },
    }));
    vi.mocked(fetchClusterJournalEvents).mockResolvedValue({ events });
    vi.mocked(fetchClusterJournalEvent).mockResolvedValue(events[0]);
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();
    expect(wrapper.findAll(".node-event-summary").map((cell) => cell.text())).toEqual([...summaries]);
    await wrapper.findAll(".node-events-row")[0].trigger("click");
    await flushPromises();
    const drawer = wrapper.get(".app-drawer-panel");
    expect(drawer.text()).toContain(previousLabel);
    expect(drawer.text()).toContain(statusLabel);
    expect(drawer.text()).toContain("ready");
    expect(drawer.text()).toContain("down");
    wrapper.unmount();
  });

  it("omits the Node column for a single node while keeping event details", async () => {
    const wrapper = mount(NodeEventsView, { props: { nodes, nodeId: "node-1" } });
    await flushPromises();

    expect(wrapper.findAll(".app-select")).toHaveLength(5);
    expect(wrapper.get(".node-events-table thead").text()).not.toContain("Node");
    expect(wrapper.find(".node-event-node").exists()).toBe(false);
    expect(wrapper.findAll(".node-events-row td")).toHaveLength(6);
    expect(fetchClusterJournalEvents).toHaveBeenCalledWith(expect.objectContaining({ nodeIDs: ["node-1"] }));
    await wrapper.get(".node-events-row").trigger("click");
    await flushPromises();
    expect(wrapper.get(".app-drawer-panel").text()).toContain("worker-1");
    wrapper.unmount();
  });

  it("keeps short labels but queries distinct Swarm names for services in different stacks", async () => {
    vi.mocked(fetchServices).mockResolvedValue({ services: [catalogService("prod", "api"), catalogService("stage", "api")] });
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    const select = wrapper.findAll(".app-select")[5];
    const options = select.findAll("button.app-select-option");
    expect(options.slice(1).map((option) => option.get(".app-select-option-label").text())).toEqual(["api", "api"]);
    expect(options.slice(1).map((option) => option.get("small").text())).toEqual(["prod", "stage"]);

    for (const [index, fullName] of [[1, "prod_api"], [2, "stage_api"]] as const) {
      await options[index].trigger("click");
      await flushPromises();
      expect(select.get("summary").text()).toBe("api");
      expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({ serviceNames: [fullName] }));
      expect(replace).toHaveBeenLastCalledWith({ query: { tab: "events", journal_service: fullName } });
      expect(options.filter((option) => option.attributes("aria-pressed") === "true")).toHaveLength(1);
    }
    wrapper.unmount();
  });

  it("preserves a service for its stack or all stacks and clears it for another stack", async () => {
    vi.mocked(fetchServices).mockResolvedValue({ services: [catalogService("prod", "api"), catalogService("stage", "api")] });
    route.query = { tab: "events", journal_service: "prod_api" };
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();
    expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({ serviceNames: ["prod_api"] }));

    const stacks = wrapper.findAll(".app-select")[4].findAll("button.app-select-option");
    await stacks[1].trigger("click");
    await flushPromises();
    expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({ stackNames: ["prod"], serviceNames: ["prod_api"] }));

    await stacks[0].trigger("click");
    await flushPromises();
    expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({ stackNames: [], serviceNames: ["prod_api"] }));

    await stacks[2].trigger("click");
    await flushPromises();
    expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({ stackNames: ["stage"], serviceNames: [] }));
    wrapper.unmount();
  });

  it.each([
    ["", "api", "api", "api"],
    ["prod", "prod_api", "prod_prod_api", "prod / prod_api"],
    ["my_stack", "my_api", "my_stack_my_api", "my_stack / my_api"],
  ])("uses the complete catalog identity for stack=%s, service=%s", async (stack, name, fullName, resourceText) => {
    vi.mocked(fetchClusterJournalEvents).mockResolvedValue({
      events: [{ ...event, stack_name: stack, service_name: fullName }],
    });
    vi.mocked(fetchServices).mockResolvedValue({ services: [catalogService(stack, name)] });
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();
    expect(wrapper.get(".node-event-resource").text()).toBe(resourceText);
    await wrapper.findAll(".app-select")[5].findAll("button.app-select-option")[1].trigger("click");
    await flushPromises();
    expect(fetchClusterJournalEvents).toHaveBeenLastCalledWith(expect.objectContaining({ serviceNames: [fullName] }));
    wrapper.unmount();
  });

  it("loads complete event data into the shared drawer", async () => {
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    await wrapper.get("tbody tr").trigger("click");
    await flushPromises();

    expect(fetchClusterJournalEvent).toHaveBeenCalledWith(event.id);
    const drawerText = wrapper.get(".app-drawer-panel").text();
    expect(drawerText).toContain("oom_killed");
    expect(drawerText).not.toContain("Producer ID");
    expect(drawerText).not.toContain("Sequence");
    wrapper.unmount();
  });

  it("keeps the time boundary stable while following a page cursor", async () => {
    vi.mocked(fetchClusterJournalEvents)
      .mockResolvedValueOnce({ events: [event], nextCursor: "next-page" })
      .mockResolvedValueOnce({ events: [] });
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    await wrapper.get(".app-pagination button:last-child").trigger("click");
    await flushPromises();

    const first = vi.mocked(fetchClusterJournalEvents).mock.calls[0][0];
    const second = vi.mocked(fetchClusterJournalEvents).mock.calls[1][0];
    expect(second.from).toBe(first.from);
    expect(second.cursor).toBe("next-page");
    wrapper.unmount();
  });
});
