import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { fetchClusterInfo } from "../../api/cluster";
import { fetchTaskResourceTimeline } from "../../api/resourceProfiles";
import TaskResourceTimeline from "./TaskResourceTimeline.vue";

vi.mock("../../api/cluster", () => ({ fetchClusterInfo: vi.fn() }));
vi.mock("../../api/resourceProfiles", () => ({ fetchTaskResourceTimeline: vi.fn() }));

const timeline = {
  container: {
    container_id: "container-one",
    kind: "swarm_task",
    workload_name: "prod_api",
    task_id: "task-one",
    slot: 1,
    node_id: "node-one",
  },
  points: [
    { bucket_ts: "2026-12-06T10:00:00Z", cpu_avg: 0.1, cpu_max: 0.2, cpu_throttled_ratio: 0, mem_avg_mb: 100, mem_max_mb: 120, oom_kills: 0 },
    { bucket_ts: "2026-12-06T10:05:00Z", cpu_avg: 0.3, cpu_max: 0.5, cpu_throttled_ratio: 0.1, mem_avg_mb: 140, mem_max_mb: 180, oom_kills: 0 },
  ],
};

describe("TaskResourceTimeline", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(fetchClusterInfo).mockResolvedValue({ journal_enabled: true });
    vi.mocked(fetchTaskResourceTimeline).mockResolvedValue(timeline);
  });

  it("renders separate CPU and RAM timelines for one task", async () => {
    const wrapper = mount(TaskResourceTimeline, { props: { taskId: "task-one" } });
    await flushPromises();

    expect(fetchTaskResourceTimeline).toHaveBeenCalledExactlyOnceWith("task-one", "1h");
    expect(wrapper.get(".task-resource-chart--cpu").text()).toContain("CPU");
    expect(wrapper.get(".task-resource-chart--ram").text()).toContain("RAM");
    expect(wrapper.findAll(".task-resource-chart")).toHaveLength(2);
    expect(wrapper.findAll(".task-resource-line--average")).toHaveLength(2);
    expect(wrapper.findAll(".task-resource-line--maximum")).toHaveLength(2);
    expect(wrapper.get(".task-resource-chart--cpu").text()).toContain("0.300 CPU");
    expect(wrapper.get(".task-resource-chart--ram").text()).toContain("180 MiB");
  });

  it("reloads the selected task and window", async () => {
    const wrapper = mount(TaskResourceTimeline, { props: { taskId: "task-one" } });
    await flushPromises();

    await wrapper.get("select").setValue("24h");
    await flushPromises();
    expect(fetchTaskResourceTimeline).toHaveBeenLastCalledWith("task-one", "24h");

    await wrapper.setProps({ taskId: "task-two" });
    await flushPromises();
    expect(fetchTaskResourceTimeline).toHaveBeenLastCalledWith("task-two", "24h");
  });

  it("stays hidden when Node Journal is disabled", async () => {
    vi.mocked(fetchClusterInfo).mockResolvedValueOnce({ journal_enabled: false });
    const wrapper = mount(TaskResourceTimeline, { props: { taskId: "task-one" } });
    await flushPromises();

    expect(wrapper.find(".task-resource-timeline").exists()).toBe(false);
    expect(fetchTaskResourceTimeline).not.toHaveBeenCalled();
  });

  it("shows an empty state for a timeline without points", async () => {
    vi.mocked(fetchTaskResourceTimeline).mockResolvedValueOnce({ ...timeline, points: [] });
    const wrapper = mount(TaskResourceTimeline, { props: { taskId: "task-one" } });
    await flushPromises();

    expect(wrapper.text()).toContain("No observations in this window.");
    expect(wrapper.find(".task-resource-chart").exists()).toBe(false);
  });

  it("shows an unavailable state when loading fails", async () => {
    vi.mocked(fetchTaskResourceTimeline).mockRejectedValueOnce(new Error("unavailable"));
    const wrapper = mount(TaskResourceTimeline, { props: { taskId: "task-one" } });
    await flushPromises();

    expect(wrapper.get('[role="alert"]').text()).toContain("Resource observations are unavailable.");
  });
});
