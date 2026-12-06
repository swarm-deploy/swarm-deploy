import { createPinia } from "pinia";
import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { fetchClusterInfo } from "../../api/cluster";
import { fetchServiceResourceProfile, type ResourceProfile } from "../../api/resourceProfiles";
import { useAssistantStore } from "../../stores/assistant";
import ServiceResourceProfile from "./ServiceResourceProfile.vue";

vi.hoisted(() => { window.matchMedia = () => ({ matches: false }) as MediaQueryList; });
vi.mock("../../api/cluster", () => ({ fetchClusterInfo: vi.fn() }));
vi.mock("../../api/resourceProfiles", () => ({ fetchServiceResourceProfile: vi.fn() }));

const data: ResourceProfile = {
  service_name: "prod_api",
  configured: { cpu_limit: 1, cpu_reservation: 0.25, mem_limit_mb: 512, mem_reservation_mb: 128, mode: "replicated", replicas: 2 },
  usage: { cpu_avg: 0.2, cpu_p95: 0.6, cpu_max: 1, cpu_throttled_ratio: 0.2, mem_avg_mb: 200, mem_p95_mb: 410, mem_max_mb: 530 },
  signals: {
    oom_kills_total: 2, mem_trend: "MONOTONIC_GROWTH", mem_skew_ratio: 2.2, cpu_skew_ratio: 1,
    leaking_containers: [{ task_id: "task", node_id: "node", container_id: "c", slope_mb_per_hour: 15, r_squared: 0.92 }],
  },
  placement_headroom: { eligible_nodes_count: 1, min_free_mem_mb: 512, max_free_mem_mb: 512, min_free_cpu: 1, max_free_cpu: 1 },
  nodes_headroom: [], observed_containers: 2, active_tasks_max: 2,
};

async function render() {
  const pinia = createPinia();
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/", component: { template: "<div />" } }] });
  await router.push("/");
  const wrapper = mount(ServiceResourceProfile, { props: { service: "prod_api" }, global: { plugins: [pinia, router] } });
  await flushPromises();
  return { wrapper, router, assistant: useAssistantStore(pinia) };
}

describe("ServiceResourceProfile", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(fetchClusterInfo).mockResolvedValue({ journal_enabled: true });
    vi.mocked(fetchServiceResourceProfile).mockResolvedValue(data);
  });

  it("renders p95 and peak bars with all diagnostic badges; switches windows", async () => {
    const { wrapper } = await render();
    expect(fetchServiceResourceProfile).toHaveBeenCalledWith("prod_api", "24h");
    expect(wrapper.text()).toContain("Resource Profile");
    expect(wrapper.get<HTMLProgressElement>('progress[aria-label="CPU p95"]').element.value).toBe(0.6);
    expect(wrapper.get<HTMLProgressElement>('progress[aria-label="RAM p95"]').element.value).toBe(410);
    expect(wrapper.get<HTMLProgressElement>('progress[aria-label="RAM max"]').element.value).toBe(512);
    expect(wrapper.text()).toContain("530 MiB");
    for (const label of ["Throttled", "OOM (2)", "Memory Leak", "Replica Skew"]) expect(wrapper.text()).toContain(label);
    await wrapper.get("select").setValue("7d");
    await flushPromises();
    expect(fetchServiceResourceProfile).toHaveBeenLastCalledWith("prod_api", "7d");
    wrapper.unmount();
  });

  it("hides the block without a configured journal or without observations", async () => {
    vi.mocked(fetchClusterInfo).mockResolvedValueOnce({ journal_enabled: false });
    const disabled = await render();
    expect(disabled.wrapper.find(".resource-profile").exists()).toBe(false);
    expect(fetchServiceResourceProfile).not.toHaveBeenCalled();
    disabled.wrapper.unmount();
    vi.mocked(fetchServiceResourceProfile).mockResolvedValueOnce({
      ...data, observed_containers: 0, active_tasks_max: 0,
      usage: { cpu_avg: 0, cpu_p95: 0, cpu_max: 0, cpu_throttled_ratio: 0, mem_avg_mb: 0, mem_p95_mb: 0, mem_max_mb: 0 },
      signals: { oom_kills_total: 0, mem_trend: "INSUFFICIENT_DATA", mem_skew_ratio: 0, cpu_skew_ratio: 0, leaking_containers: [] },
    });
    const empty = await render();
    expect(empty.wrapper.find(".resource-profile").exists()).toBe(false);
    empty.wrapper.unmount();
  });

  it("prefills a new assistant chat only when enabled", async () => {
    const { wrapper, router, assistant } = await render();
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query.assistant).toBe("new");
    expect(assistant.prefilledPrompt).toContain("prod_api over 24h");
    expect(assistant.prefilledPrompt).toContain("placement headroom");
    assistant.enabled = false;
    await flushPromises();
    expect(wrapper.find("button").exists()).toBe(false);
    wrapper.unmount();
  });

  it("does not display a misleading percentage for unlimited resources", async () => {
    vi.mocked(fetchServiceResourceProfile).mockResolvedValueOnce({ ...data, configured: { ...data.configured, cpu_limit: 0, mem_limit_mb: 0 } });
    const { wrapper } = await render();
    expect(wrapper.findAll("progress")).toHaveLength(0);
    expect(wrapper.text()).toContain("Unlimited");
    wrapper.unmount();
  });

  it("keeps the selector usable when another window has no data or fails", async () => {
    const { wrapper } = await render();
    vi.mocked(fetchServiceResourceProfile).mockRejectedValueOnce(new Error("unavailable"));
    await wrapper.get("select").setValue("1h");
    await flushPromises();
    expect(wrapper.text()).toContain("Resource observations are unavailable.");
    expect(wrapper.findAll("progress")).toHaveLength(0);
    await wrapper.get("select").setValue("24h");
    await flushPromises();
    expect(wrapper.findAll("progress")).toHaveLength(3);
    wrapper.unmount();
  });
});
