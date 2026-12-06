import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fetchNodeTopConsumers } from "../../api/resourceProfiles";
import NodeTopConsumers from "./NodeTopConsumers.vue";

vi.mock("../../api/resourceProfiles", () => ({ fetchNodeTopConsumers: vi.fn() }));

const container = { node_id: "node", container_id: "c", task_id: "", slot: 0, workload_name: "noisy", kind: "standalone" };
describe("NodeTopConsumers", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(fetchNodeTopConsumers).mockResolvedValue({
      containers: [
        { container, mem_max_mb: 1500, cpu_max: 0.8, oom_kills: 2 },
        { container: { ...container, container_id: "c2", kind: "compose", workload_name: "metrics" }, mem_max_mb: 500, cpu_max: 0.2, oom_kills: 0 },
      ],
    });
  });
  it("loads all workload kinds only when expanded and updates the backend sorting", async () => {
    const wrapper = mount(NodeTopConsumers, { props: { nodeId: "node" } });
    expect(fetchNodeTopConsumers).not.toHaveBeenCalled();
    const details = wrapper.get<HTMLDetailsElement>("details");
    details.element.open = true;
    await details.trigger("toggle");
    await flushPromises();
    expect(fetchNodeTopConsumers).toHaveBeenCalledWith("node", "1h", 10, "mem_max");
    expect(wrapper.get("table").text()).toContain("standalone");
    expect(wrapper.get("table").text()).toContain("compose");
    expect(wrapper.get("table").text()).toContain("noisy");
    await wrapper.get("select").setValue("cpu_max");
    await flushPromises();
    expect(fetchNodeTopConsumers).toHaveBeenLastCalledWith("node", "1h", 10, "cpu_max");
    await wrapper.get("select").setValue("oom_kills");
    await flushPromises();
    expect(fetchNodeTopConsumers).toHaveBeenLastCalledWith("node", "1h", 10, "oom_kills");
    wrapper.unmount();
  });

  it("shows a useful empty state instead of an empty table", async () => {
    vi.mocked(fetchNodeTopConsumers).mockResolvedValueOnce({ containers: [] });
    const wrapper = mount(NodeTopConsumers, { props: { nodeId: "node" } });
    const details = wrapper.get<HTMLDetailsElement>("details");
    details.element.open = true;
    await details.trigger("toggle");
    await flushPromises();
    expect(wrapper.text()).toContain("No observations in this window.");
    expect(wrapper.find("table").exists()).toBe(false);
    wrapper.unmount();
  });
});
