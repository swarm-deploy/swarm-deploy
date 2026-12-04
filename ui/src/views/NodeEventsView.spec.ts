import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { fetchClusterJournalEvent, fetchClusterJournalEvents } from "../api/cluster";
import { fetchServices } from "../api/services";
import type { ClusterJournalEvent, NodeInfo } from "../api/types";
import NodeEventsView from "./NodeEventsView.vue";

vi.mock("../api/cluster", () => ({
  fetchClusterJournalEvents: vi.fn(),
  fetchClusterJournalEvent: vi.fn(),
}));
vi.mock("../api/services", () => ({ fetchServices: vi.fn() }));
vi.mock("vue-router", () => ({
  useRoute: () => ({ query: { tab: "events" } }),
  useRouter: () => ({ replace: vi.fn().mockResolvedValue(undefined) }),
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
  service_name: "postgres",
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

const nodes: NodeInfo[] = [{
  id: "node-1",
  hostname: "worker-1",
  status: "ready",
  availability: "active",
  manager_status: "worker",
  engine_version: "29.8.1",
  addr: "192.0.2.10",
  cpu_nano: 2_000_000_000,
  memory_bytes: 4_000_000_000,
}];

describe("NodeEventsView", () => {
  beforeEach(() => {
    vi.mocked(fetchClusterJournalEvents).mockReset();
    vi.mocked(fetchClusterJournalEvent).mockReset();
    vi.mocked(fetchServices).mockReset();
    vi.mocked(fetchClusterJournalEvents).mockResolvedValue({ events: [event] });
    vi.mocked(fetchClusterJournalEvent).mockResolvedValue({ ...event, raw: "{\"status\":\"die\"}" });
    vi.mocked(fetchServices).mockResolvedValue({ services: [] });
  });

  it("uses the shared filters and table without a local search field", async () => {
    const wrapper = mount(NodeEventsView, { props: { nodes } });
    await flushPromises();

    expect(wrapper.findAll(".app-select")).toHaveLength(6);
    expect(wrapper.find('input[type="search"]').exists()).toBe(false);
    expect(wrapper.text()).toContain("worker-1");
    expect(wrapper.text()).toContain("container die");
    expect(wrapper.text()).toContain("infra / postgres");
    expect(wrapper.text()).toContain("Container exited with a non-zero code");
    expect(fetchClusterJournalEvents).toHaveBeenCalledWith(expect.objectContaining({ limit: 100 }));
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
    expect(wrapper.get(".node-event-raw").text()).toContain('"status":"die"');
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
