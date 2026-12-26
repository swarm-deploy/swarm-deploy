import { createPinia } from "pinia";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { fetchClusterInfo } from "../../api/cluster";
import { fetchServiceResourceProfile, type ResourceProfile } from "../../api/resourceProfiles";
import { i18n } from "../../i18n";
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

const spec = { requested_cpu_nano: 250_000_000, limit_cpu_nano: 1_000_000_000, requested_ram_bytes: 128 * 1024 * 1024, limit_ram_bytes: 512 * 1024 * 1024 };

async function render(withSpec = true, stack = "prod", service = "api") {
  const pinia = createPinia();
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/services/:stack/:service", name: "service-details", component: { template: "<div />" } }],
  });
  await router.push({ name: "service-details", params: { stack, service } });
  const wrapper = mount(ServiceResourceProfile, {
    props: { service: `${stack}_${service}`, spec: withSpec ? spec : undefined },
    global: { plugins: [pinia, router] },
  });
  await flushPromises();
  return { wrapper, router, assistant: useAssistantStore(pinia) };
}

function row(wrapper: Awaited<ReturnType<typeof render>>["wrapper"], name: string) {
  return wrapper.findAll("tbody tr").find((tr) => tr.get("th").text() === name)!;
}

async function selectWindow(wrapper: Awaited<ReturnType<typeof render>>["wrapper"], window: string) {
  const option = wrapper.findAll(".app-select-option").find((button) => button.text() === window)!;
  await option.trigger("click");
  await flushPromises();
}

describe("ServiceResourceProfile", () => {
  afterEach(() => { i18n.global.locale.value = "en"; });
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(fetchClusterInfo).mockResolvedValue({ journal_enabled: true });
    vi.mocked(fetchServiceResourceProfile).mockResolvedValue(data);
  });

  it("renders a single symmetric resource table with P95 bars, maximums and diagnostics; switches windows", async () => {
    const { wrapper } = await render();
    expect(fetchServiceResourceProfile).toHaveBeenCalledWith("prod_api", "24h");
    expect(wrapper.get("h3").text()).toBe("Resources");
    expect(wrapper.findAll("table")).toHaveLength(1);
    expect(wrapper.get("thead").text()).toBe("CPURAM");
    expect(row(wrapper, "Reservation").findAll("td").map((td) => td.text())).toEqual(["0.25 CPU", "128 MiB"]);
    expect(row(wrapper, "Limit").findAll("td").map((td) => td.text())).toEqual(["1 CPU", "512 MiB"]);
    expect(row(wrapper, "Average").findAll("td").map((td) => td.text())).toEqual(["0.2 CPU", "200 MiB"]);
    expect(row(wrapper, "Maximum").findAll("td").map((td) => td.text())).toEqual(["1 CPU", "530 MiB"]);
    expect(row(wrapper, "Maximum").get(".resource-limit-exceeded").text()).toBe("530 MiB");
    expect(wrapper.get(".app-select > summary").text()).toContain("24h");
    expect(wrapper.get(".app-select > summary").attributes("aria-label")).toBe("Window");
    expect(wrapper.get<HTMLProgressElement>('progress[aria-label="CPU P95"]').element.value).toBe(0.6);
    expect(wrapper.get<HTMLProgressElement>('progress[aria-label="RAM P95"]').element.value).toBe(410);
    expect(wrapper.findAll("progress")).toHaveLength(2);
    expect(row(wrapper, "P95").text()).toContain("60%");
    expect(row(wrapper, "P95").find(".resource-near-limit").exists()).toBe(true);
    expect(wrapper.text()).toContain("530 MiB");
    for (const label of ["Throttled", "OOM (2)", "Memory Leak", "Replica Skew"]) expect(wrapper.text()).toContain(label);
    await selectWindow(wrapper, "7d");
    expect(fetchServiceResourceProfile).toHaveBeenLastCalledWith("prod_api", "7d");
    wrapper.unmount();
  });

  it("keeps settings visible without a journal or observations", async () => {
    vi.mocked(fetchClusterInfo).mockResolvedValueOnce({ journal_enabled: false });
    const disabled = await render();
    expect(disabled.wrapper.find(".resource-profile").exists()).toBe(true);
    expect(disabled.wrapper.find(".app-select").exists()).toBe(false);
    expect(row(disabled.wrapper, "Limit").text()).toContain("512 MiB");
    expect(disabled.wrapper.findAll("tbody tr")).toHaveLength(2);
    expect(fetchServiceResourceProfile).not.toHaveBeenCalled();
    disabled.wrapper.unmount();
    vi.mocked(fetchServiceResourceProfile).mockResolvedValueOnce({
      ...data, observed_containers: 0, active_tasks_max: 0,
      usage: { cpu_avg: 0, cpu_p95: 0, cpu_max: 0, cpu_throttled_ratio: 0, mem_avg_mb: 0, mem_p95_mb: 0, mem_max_mb: 0 },
      signals: { oom_kills_total: 0, mem_trend: "INSUFFICIENT_DATA", mem_skew_ratio: 0, cpu_skew_ratio: 0, leaking_containers: [] },
    });
    const empty = await render();
    expect(empty.wrapper.text()).toContain("No observations");
    expect(row(empty.wrapper, "Reservation").text()).toContain("128 MiB");
    expect(empty.wrapper.findAll("progress")).toHaveLength(0);
    expect(empty.wrapper.find(".app-select").exists()).toBe(true);
    empty.wrapper.unmount();
  });

  it.each([
    ["en", "7d", "over 7d"],
    ["ru", "1h", "за 1h"],
  ] as const)("prefills an editable resource analysis with a separate service reference in %s", async (locale, period, phrase) => {
    i18n.global.locale.value = locale;
    vi.mocked(fetchServiceResourceProfile).mockResolvedValue({ ...data, service_name: "prod_eu_web_api" });
    const { wrapper, router, assistant } = await render(true, "prod_eu", "web_api");
    await selectWindow(wrapper, period);
    const send = vi.spyOn(assistant, "sendMessage");
    await wrapper.get(".resource-analyze").trigger("click");
    await flushPromises();
    expect(send).not.toHaveBeenCalled();
    expect(router.currentRoute.value.query.assistant).toBe("new");
    expect(assistant.prefilledPrompt?.text).toContain(phrase);
    expect(assistant.prefilledPrompt?.text).toContain("placement headroom");
    expect(assistant.prefilledPrompt?.text).not.toMatch(/prod_eu|web_api/);
    expect(assistant.prefilledPrompt?.context).toEqual([{ type: "service", params: { stack: "prod_eu", service: "web_api" } }]);
    expect(assistant.chatMode).toBe("prepared");
    assistant.enabled = false;
    await flushPromises();
    expect(wrapper.find(".resource-analyze").exists()).toBe(false);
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
    await selectWindow(wrapper, "1h");
    expect(wrapper.text()).toContain("Resource observations are unavailable.");
    expect(wrapper.findAll("progress")).toHaveLength(0);
    await selectWindow(wrapper, "24h");
    expect(wrapper.findAll("progress")).toHaveLength(2);
    wrapper.unmount();
  });

  it("distinguishes tiny nonzero CPU usage from zero and localizes the resource table", async () => {
    i18n.global.locale.value = "ru";
    vi.mocked(fetchServiceResourceProfile).mockResolvedValueOnce({ ...data, usage: { ...data.usage, cpu_avg: 0.00001, cpu_p95: 0 } });
    const { wrapper } = await render();
    expect(wrapper.get("h3").text()).toBe("Ресурсы");
    expect(wrapper.text()).toContain("На реплику");
    expect(row(wrapper, "Среднее").text()).toContain("<0,001 CPU");
    expect(row(wrapper, "P95").text()).toContain("0 CPU");
    expect(wrapper.get(".app-select > summary").attributes("aria-label")).toBe("Период");
    wrapper.unmount();
  });

  it("supports a resource profile even without a catalog spec", async () => {
    const { wrapper } = await render(false);
    expect(row(wrapper, "Limit").text()).toContain("512 MiB");
    wrapper.unmount();
  });
});
