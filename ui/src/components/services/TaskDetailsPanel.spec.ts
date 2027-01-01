import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia } from "pinia";
import { nextTick } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { SwarmTaskDetails } from "../../api/types";
import { i18n } from "../../i18n";
import TaskDetailsPanel from "./TaskDetailsPanel.vue";

vi.mock("./TaskResourceTimeline.vue", () => ({
  default: {
    props: ["taskId", "enabled"],
    template: '<div class="task-resource-timeline-stub">{{ taskId }}</div>',
  },
}));

const apiMocks = vi.hoisted(() => ({
  fetchClusterInfo: vi.fn(),
  fetchClusterJournalEvents: vi.fn(),
  openTaskLogsStream: vi.fn(),
}));

vi.mock("../../api/cluster", () => apiMocks);
vi.mock("../../api/overview", () => ({ openTaskLogsStream: apiMocks.openTaskLogsStream }));

enableAutoUnmount(afterEach);

const secret = "synthetic-password=значение";
const encodedSecret = btoa(String.fromCharCode(...new TextEncoder().encode(secret)));

function task(id = "task-one"): SwarmTaskDetails {
  return {
    id,
    service_id: "service-one",
    node_id: "node-one",
    slot: 1,
    desired_state: "running",
    current_state: "running",
    created_at: "2026-10-28T20:00:00Z",
    updated_at: "2026-10-28T20:01:00Z",
    container_id: "container-one",
    image: "example/api:v1",
    environment: [
      { name: "PLAIN", value: "left=right", encoded: false },
      { name: "EMPTY", value: "", encoded: false },
      { name: "SECRET", value: encodedSecret, encoded: true },
    ],
  };
}

function mountTaskDetails(taskDetails: SwarmTaskDetails | null = task(), loading = false) {
  return mount(TaskDetailsPanel, {
    props: { logsTaskId: taskDetails?.id ?? "task-one", task: taskDetails, loading, error: "" },
    global: { plugins: [createPinia()] },
  });
}

async function selectEnvironment(wrapper: VueWrapper): Promise<void> {
  await wrapper.get("#task-environment-tab").trigger("click");
}

describe("TaskDetailsPanel", () => {
  const writeText = vi.fn().mockResolvedValue(undefined);

  beforeEach(() => {
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    writeText.mockClear();
    apiMocks.fetchClusterInfo.mockResolvedValue({ journal_enabled: true });
    apiMocks.fetchClusterJournalEvents.mockResolvedValue({ events: [] });
  });

  afterEach(() => {
    i18n.global.locale.value = "en";
    vi.unstubAllGlobals();
  });

  it("keeps the existing overview and environment count when embedded without Logs", async () => {
    const wrapper = mount(TaskDetailsPanel, { props: { task: task(), loading: false, error: "" } });
    await flushPromises();

    expect(wrapper.find("#task-logs-tab").exists()).toBe(false);
    expect(wrapper.get(".realtime-task-tab-count").text()).toBe("3");
    expect(wrapper.get(".realtime-task-tabs").attributes("role")).toBe("tablist");
    expect(wrapper.get("#task-overview-tab").attributes("aria-selected")).toBe("true");
    expect(wrapper.get("#task-overview-panel").attributes("role")).toBe("tabpanel");
    expect(wrapper.find("#task-environment-panel").exists()).toBe(false);
    expect(wrapper.find("#task-overview-title").exists()).toBe(false);
    expect(wrapper.get(".realtime-task-runtime").findAll(":scope > div")).toHaveLength(3);
    expect(wrapper.get(".realtime-task-identifiers").text()).not.toContain("Slot");
    expect(wrapper.find(".task-resource-timeline-stub").exists()).toBe(false);
  });

  it("shows task graphs only on the Usage tab and switches to Environment", async () => {
    const wrapper = mountTaskDetails();
    await flushPromises();

    await wrapper.get("#task-usage-tab").trigger("click");
    expect(wrapper.get("#task-usage-tab").attributes("aria-selected")).toBe("true");
    expect(wrapper.get("#task-usage-panel").attributes("aria-labelledby")).toBe("task-usage-tab");
    expect(wrapper.get(".task-resource-timeline-stub").text()).toBe("task-one");
    expect(wrapper.find("#task-overview-panel").exists()).toBe(false);

    await selectEnvironment(wrapper);

    expect(wrapper.get("#task-environment-tab").attributes("aria-selected")).toBe("true");
    expect(wrapper.get("#task-environment-panel").attributes("aria-labelledby")).toBe("task-environment-tab");
    expect(wrapper.find("#task-overview-panel").exists()).toBe(false);
    expect(wrapper.find("#task-environment-panel h4").exists()).toBe(false);
    expect(wrapper.text()).not.toContain("Runtime");
  });

  it("hides the Usage tab when Node Journal is disabled", async () => {
    apiMocks.fetchClusterInfo.mockResolvedValueOnce({ journal_enabled: false });
    const wrapper = mountTaskDetails();
    await flushPromises();

    expect(wrapper.find("#task-usage-tab").exists()).toBe(false);
  });

  it("opens the log stream for the selected task before details load and closes it when leaving Logs", async () => {
    const firstStream = Object.assign(new EventTarget(), { close: vi.fn() });
    const secondStream = Object.assign(new EventTarget(), { close: vi.fn() });
    apiMocks.openTaskLogsStream.mockReset().mockReturnValueOnce(firstStream).mockReturnValueOnce(secondStream);
    const wrapper = mountTaskDetails(null, true);

    expect(apiMocks.openTaskLogsStream).not.toHaveBeenCalled();
    await wrapper.get("#task-logs-tab").trigger("click");

    expect(wrapper.get("#task-logs-tab").text()).toBe("Logs");
    expect(wrapper.get("#task-logs-panel").attributes("aria-labelledby")).toBe("task-logs-tab");
    expect(apiMocks.openTaskLogsStream).toHaveBeenCalledExactlyOnceWith("task-one", expect.objectContaining({ follow: true }));
    await wrapper.setProps({ task: task(), loading: false });
    expect(wrapper.get("#task-logs-tab").attributes("aria-selected")).toBe("true");
    expect(firstStream.close).not.toHaveBeenCalled();

    await selectEnvironment(wrapper);
    expect(firstStream.close).toHaveBeenCalledTimes(1);

    await wrapper.setProps({ logsTaskId: "task-two", task: task("task-two") });
    await wrapper.get("#task-logs-tab").trigger("click");
    expect(apiMocks.openTaskLogsStream).toHaveBeenLastCalledWith("task-two", expect.objectContaining({ follow: true }));
    wrapper.unmount();
    expect(secondStream.close).toHaveBeenCalledTimes(1);
  });

  it("loads exact task events only after the Events tab is selected", async () => {
    apiMocks.fetchClusterJournalEvents.mockResolvedValue({ events: [{
      id: "event-one",
      producer_id: "node-journal-node-one",
      node_id: "node-one",
      sequence: 12,
      occurred_at: "2026-10-28T20:00:30Z",
      received_at: "2026-10-28T20:00:31Z",
      source: "docker",
      scope: "swarm",
      object_type: "container",
      action: "oom",
      actor_id: "container-one",
      actor_name: "infra_api.1",
      stack_name: "infra",
      service_name: "api",
      task_id: "task-one",
      task_name: "infra_api.1",
      container_id: "container-one",
      image: "example/api:v1",
      exit_code: 137,
      attributes: { signal: "SIGKILL" },
      severity: "critical",
      severity_reason: "container_oom",
      classifier: "docker-events/v1",
    }] });
    const wrapper = mountTaskDetails();

    expect(apiMocks.fetchClusterJournalEvents).not.toHaveBeenCalled();
    await wrapper.get("#task-events-tab").trigger("click");
    await flushPromises();

    expect(apiMocks.fetchClusterJournalEvents).toHaveBeenCalledExactlyOnceWith({
      from: "2026-10-28T20:00:00Z",
      taskIDs: ["task-one"],
      limit: 50,
      cursor: undefined,
    });
    expect(wrapper.get("#task-events-panel").attributes("aria-labelledby")).toBe("task-events-tab");
    expect(wrapper.get(".realtime-task-event-columns").text()).toContain("Description");
    expect(wrapper.get(".realtime-task-event summary").text()).toContain("Container ran out of memory");
    expect(wrapper.get(".realtime-task-event summary").text()).not.toContain("container oom");
    expect(wrapper.get(".realtime-task-event-severity").text()).toBe("Critical");
    expect(wrapper.find(".realtime-task-event .app-status-badge").exists()).toBe(false);

    await wrapper.get(".realtime-task-event summary").trigger("click");
    expect(wrapper.get(".realtime-task-event-details").text()).toContain("container oom");
    expect(wrapper.get(".realtime-task-event-details").text()).toContain("container-one");
    expect(wrapper.get(".realtime-task-event-attributes").text()).toContain("Signal");
    expect(wrapper.get(".realtime-task-event-attributes").text()).toContain("SIGKILL");

    i18n.global.locale.value = "ru";
    await nextTick();
    expect(wrapper.get(".realtime-task-event summary").text()).toContain("Контейнер остановлен из-за нехватки памяти");
    expect(wrapper.get(".realtime-task-event-attributes").text()).toContain("Сигнал");
  });

  it("shows task event empty and error states", async () => {
    const empty = mountTaskDetails();
    await empty.get("#task-events-tab").trigger("click");
    await flushPromises();
    expect(empty.text()).toContain("No events were recorded for this task.");
    empty.unmount();

    apiMocks.fetchClusterJournalEvents.mockRejectedValue(new Error("journal unavailable"));
    const failed = mountTaskDetails();
    await failed.get("#task-events-tab").trigger("click");
    await flushPromises();
    expect(failed.get('[role="alert"]').text()).toContain("Failed to load task events: journal unavailable");
  });

  it("keeps the active tab for same-task refreshes and resets it when the task changes", async () => {
    const initialTask = task();
    const wrapper = mountTaskDetails(initialTask);
    await selectEnvironment(wrapper);

    await wrapper.setProps({ task: { ...initialTask, updated_at: "2026-10-28T20:02:00Z" } });
    expect(wrapper.get("#task-environment-tab").attributes("aria-selected")).toBe("true");

    await wrapper.setProps({ logsTaskId: "task-two", task: task("task-two") });
    expect(wrapper.get("#task-overview-tab").attributes("aria-selected")).toBe("true");
    expect(wrapper.find("#task-environment-panel").exists()).toBe(false);
    expect(wrapper.get("#task-overview-panel").text()).toContain("Runtime");
  });

  it("does not present a running task's absent or default exit code as zero", async () => {
    const running = task();
    running.exit_code = 0;
    const wrapper = mountTaskDetails(running);

    expect(wrapper.get(".realtime-task-runtime > div:nth-child(3) dd").text()).toBe("—");

    await wrapper.setProps({ task: { ...running, current_state: "complete" } });
    expect(wrapper.get(".realtime-task-runtime > div:nth-child(3) dd").text()).toBe("0");

    await wrapper.setProps({ task: { ...running, current_state: "failed", exit_code: undefined } });
    expect(wrapper.get(".realtime-task-runtime > div:nth-child(3) dd").text()).toBe("—");
  });

  it.each([
    {
      reference: "registry.example.test:5000/team/api:v1.5.0",
      name: "registry.example.test:5000/team/api",
      tag: "v1.5.0",
      digest: "",
    },
    {
      reference: "registry.example.test:5000/team/api",
      name: "registry.example.test:5000/team/api",
      tag: "",
      digest: "",
    },
    {
      reference: "team/api@sha256:1234567890abcdef1234567890abcdef",
      name: "team/api",
      tag: "",
      digest: "sha256:12345678...0abcdef",
    },
    {
      reference: "team/api:stable@sha256:abcdef1234567890abcdef1234567890",
      name: "team/api",
      tag: "stable",
      digest: "sha256:abcdef12...4567890",
    },
  ])("parses image reference $reference without inventing missing parts", ({ reference, name, tag, digest }) => {
    const wrapper = mountTaskDetails({ ...task(), image: reference });

    expect(wrapper.get(".realtime-task-image-primary code").text()).toBe(name);
    const tagNode = wrapper.find(".realtime-task-image-tag");
    const digestNode = wrapper.find(".realtime-task-image-digest");
    expect(tagNode.exists()).toBe(Boolean(tag));
    expect(digestNode.exists()).toBe(Boolean(digest));
    if (tag) expect(tagNode.text()).toBe(tag);
    if (digest) expect(digestNode.text()).toBe(digest);
    expect(wrapper.get(".realtime-task-image-primary").find(".app-copy-button").exists()).toBe(true);
    expect(wrapper.find(".realtime-task-image-meta").exists()).toBe(Boolean(tag || digest));
  });

  it("copies complete image references and identifiers from icon buttons", async () => {
    const image = "registry.example.test:5000/very/long/repository/api:v1@sha256:abcdef1234567890";
    const id = "task-0123456789abcdefghijklmnopqrstuvwxyz";
    const wrapper = mountTaskDetails({ ...task(id), image });

    expect(wrapper.get(".realtime-task-image-primary code").attributes("title")).toBe("registry.example.test:5000/very/long/repository/api");
    await wrapper.get('[aria-label="Copy full image reference"]').trigger("click");
    expect(writeText).toHaveBeenLastCalledWith(image);
    expect(wrapper.find('[aria-label="Image reference copied"] .app-copy-button-check').exists()).toBe(true);

    expect(wrapper.get('.realtime-task-identifiers code[title^="task-"]').attributes("title")).toBe(id);
    await wrapper.get('[aria-label="Copy task id"]').trigger("click");
    expect(writeText).toHaveBeenLastCalledWith(id);
    expect(wrapper.find('[aria-label="Task ID copied"] .app-copy-button-check').exists()).toBe(true);
    expect(wrapper.text()).not.toContain("Click to copy");
  });

  it("shows missing image and identifier values without copy actions", () => {
    const wrapper = mountTaskDetails({ ...task(), image: "", service_id: "", node_id: "", container_id: "" });

    expect(wrapper.find('[aria-label="Copy full image reference"]').exists()).toBe(false);
    expect(wrapper.find('[aria-label="Copy service id"]').exists()).toBe(false);
    expect(wrapper.find('[aria-label="Copy node id"]').exists()).toBe(false);
    expect(wrapper.find('[aria-label="Copy container id"]').exists()).toBe(false);
    expect(wrapper.findAll(".realtime-task-missing, .app-identifier-missing").length).toBeGreaterThanOrEqual(4);
  });

  it("shows plain and empty values while keeping encoded values out of the DOM by default", async () => {
    const wrapper = mountTaskDetails();
    await selectEnvironment(wrapper);

    expect(wrapper.text()).toContain("left=right");
    expect(wrapper.text()).toContain("(empty)");
    expect(wrapper.html()).not.toContain(secret);
    expect(wrapper.find('[aria-label="Show value for SECRET"]').exists()).toBe(true);
    expect(wrapper.get("#task-environment-tab").text()).toBe("Environment");
  });

  it("decodes UTF-8 Base64 for reveal and copies the original decoded value", async () => {
    const wrapper = mountTaskDetails();
    await selectEnvironment(wrapper);

    await wrapper.get('[aria-label="Show value for SECRET"]').trigger("click");
    expect(wrapper.text()).toContain(secret);
    expect(wrapper.find('[aria-label="Hide value for SECRET"]').exists()).toBe(true);

    await wrapper.get('[aria-label="Copy value for SECRET"]').trigger("click");
    expect(writeText).toHaveBeenCalledWith(secret);
    expect(wrapper.find('[aria-label="Value copied for SECRET"] .app-copy-button-check').exists()).toBe(true);

    await wrapper.get('[aria-label="Hide value for SECRET"]').trigger("click");
    expect(wrapper.html()).not.toContain(secret);
    expect(wrapper.find('[aria-label="Show value for SECRET"]').exists()).toBe(true);
  });

  it("switches and copies only the selected variable, resetting to resolved values on task change", async () => {
    const environment = [
      { name: "INSTANCE", value: "{{.Task.Name}}", resolved_value: "api.1.first", encoded: false },
      { name: "ZONE", value: '{{index .Service.Labels "zone"}}', resolved_value: "", encoded: false },
      { name: "UNKNOWN", value: "{{.Node.Hostname}}", encoded: false },
    ];
    const wrapper = mountTaskDetails({ ...task(), environment });
    await selectEnvironment(wrapper);
    expect(wrapper.text()).toContain("api.1.first");
    expect(wrapper.text()).toContain("(empty)");
    expect(wrapper.text()).toContain("{{.Node.Hostname}}");
    expect(wrapper.find('[aria-label="Show template for UNKNOWN"]').exists()).toBe(false);
    await wrapper.get('[aria-label="Copy value for INSTANCE"]').trigger("click");
    expect(writeText).toHaveBeenLastCalledWith("api.1.first");

    await wrapper.get('[aria-label="Show template for INSTANCE"]').trigger("click");
    expect(wrapper.text()).toContain("{{.Task.Name}}");
    expect(wrapper.text()).not.toContain("api.1.first");
    expect(wrapper.text()).toContain("(empty)");
    await wrapper.get('[aria-label="Copy value for INSTANCE"]').trigger("click");
    expect(writeText).toHaveBeenLastCalledWith("{{.Task.Name}}");
    await wrapper.get('[aria-label="Show resolved value for INSTANCE"]').trigger("click");
    expect(wrapper.text()).toContain("api.1.first");

    await wrapper.get('[aria-label="Show template for INSTANCE"]').trigger("click");
    await wrapper.setProps({ logsTaskId: "next", task: { ...task("next"), environment } });
    await selectEnvironment(wrapper);
    expect(wrapper.text()).toContain("api.1.first");
    expect(wrapper.text()).not.toContain("{{.Task.Name}}");
  });

  it("keeps duplicate names independent when filtering, revealing and copying templates", async () => {
    const environment = [
      { name: "OTHER", value: "literal", encoded: false },
      { name: "SECRET", value: btoa("{{.Node.Hostname}}"), resolved_value: btoa("worker1"), encoded: true },
      { name: "SECRET", value: btoa("{{.Task.Name}}"), resolved_value: btoa("api.1.t1"), encoded: true },
    ];
    const wrapper = mountTaskDetails({ ...task(), environment });
    await selectEnvironment(wrapper);
    const search = wrapper.get('input[type="search"]');
    await search.setValue("secret");
    await wrapper.findAll('[aria-label="Show template for SECRET"]')[0].trigger("click");
    await wrapper.findAll('[aria-label="Show value for SECRET"]')[0].trigger("click");
    await search.setValue("");

    expect(wrapper.text()).toContain("{{.Node.Hostname}}");
    expect(wrapper.text()).not.toContain("{{.Task.Name}}");
    expect(wrapper.text()).not.toContain("api.1.t1");
    const copies = wrapper.findAll('[aria-label="Copy value for SECRET"]');
    await copies[0].trigger("click");
    expect(writeText).toHaveBeenLastCalledWith("{{.Node.Hostname}}");
    await copies[1].trigger("click");
    expect(writeText).toHaveBeenLastCalledWith("api.1.t1");
  });

  it("keeps both forms masked until reveal and decodes whichever is selected", async () => {
    const original = "password-{{.Task.ID}}";
    const environment = [{ name: "SECRET", value: btoa(original), resolved_value: encodedSecret, encoded: true }];
    const wrapper = mountTaskDetails({ ...task(), environment });
    await selectEnvironment(wrapper);
    expect(wrapper.html()).not.toContain(secret);
    await wrapper.get('[aria-label="Show template for SECRET"]').trigger("click");
    expect(wrapper.html()).not.toContain(original);
    await wrapper.get('[aria-label="Show value for SECRET"]').trigger("click");
    expect(wrapper.text()).toContain(original);
    await wrapper.get('[aria-label="Show resolved value for SECRET"]').trigger("click");
    expect(wrapper.text()).toContain(secret);
    await wrapper.get('[aria-label="Copy value for SECRET"]').trigger("click");
    expect(writeText).toHaveBeenLastCalledWith(secret);
  });

  it("hides revealed sensitive values when switching tasks", async () => {
    const wrapper = mountTaskDetails();
    await selectEnvironment(wrapper);
    await wrapper.get('[aria-label="Show value for SECRET"]').trigger("click");
    expect(wrapper.text()).toContain(secret);

    await wrapper.setProps({ logsTaskId: "task-two", task: task("task-two") });
    await nextTick();
    await selectEnvironment(wrapper);
    expect(wrapper.html()).not.toContain(secret);
    expect(wrapper.find('[aria-label="Show value for SECRET"]').exists()).toBe(true);
  });

  it("filters variables by name case-insensitively", async () => {
    const wrapper = mountTaskDetails();
    await selectEnvironment(wrapper);
    await wrapper.get<HTMLInputElement>('.realtime-env-search input').setValue("plain");
    expect(wrapper.findAll(".realtime-environment-row")).toHaveLength(1);
    expect(wrapper.text()).toContain("PLAIN");
    expect(wrapper.get("#task-environment-tab").text()).toBe("Environment");
  });

  it("copies the variable value and does not offer a copy-name action", async () => {
    const wrapper = mountTaskDetails();
    await selectEnvironment(wrapper);

    await wrapper.get('[aria-label="Copy value for PLAIN"]').trigger("click");

    expect(writeText).toHaveBeenCalledWith("left=right");
    expect(wrapper.find('[aria-label="Value copied for PLAIN"] .app-copy-button-check').exists()).toBe(true);
    expect(wrapper.find('[aria-label^="Copy variable name"]').exists()).toBe(false);
  });

  it("shows an empty state when no variable names match", async () => {
    const wrapper = mountTaskDetails();
    await selectEnvironment(wrapper);

    await wrapper.get<HTMLInputElement>('.realtime-env-search input').setValue("missing-variable");

    expect(wrapper.findAll(".realtime-environment-row")).toHaveLength(0);
    expect(wrapper.text()).toContain("No variables match the search.");
  });
});
