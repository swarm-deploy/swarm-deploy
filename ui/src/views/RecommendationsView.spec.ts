import { flushPromises, mount } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fetchRecommendations } from "../api/overview";
import type { Recommendation } from "../api/types";
import { i18n } from "../i18n";
import RecommendationsView from "./RecommendationsView.vue";

vi.mock("../api/overview", () => ({ fetchRecommendations: vi.fn() }));
const recommendation = (stack: string): Recommendation => ({
  severity: "medium", type: "custom.image.pin", subject: { stack, service: "api" },
  source: { file: "app.yaml", digest: "sha256:abc", commit: "abcdef" },
  title: `Pin ${stack} image`, recommendation: `Pin ${stack} image`, created_at: "2026-10-10T10:00:00Z",
});
async function render(path = "/recommendations?stack_name=app&keep=value") {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: "/recommendations", component: RecommendationsView },
  ] });
  await router.push(path);
  const wrapper = mount(RecommendationsView, { global: { plugins: [router] } });
  await flushPromises();
  return { wrapper, router };
}

const stackTrigger = 'summary[aria-label="Filter recommendations by stack"]';
const filterToggle = 'button[aria-controls="recommendations-filter-panel"]';

describe("Recommendation stack links", () => {
  beforeEach(() => {
    vi.mocked(fetchRecommendations).mockReset();
    vi.mocked(fetchRecommendations).mockResolvedValue({ recommendations: [recommendation("app"), recommendation("infra")] });
  });
  afterEach(() => { i18n.global.locale.value = "en"; });

  it("localizes static advice and preserves legacy advice with variable pairs", async () => {
    i18n.global.locale.value = "ru";
    const legacyAdvice = "MYSQL_ROOT_PASSWORD -> MYSQL_ROOT_PASSWORD_FILE; MYSQL_PASSWORD -> MYSQL_PASSWORD_FILE";
    vi.mocked(fetchRecommendations).mockResolvedValue({ recommendations: [
      { ...recommendation("app"), type: "service.image.latest" },
      { ...recommendation("app"), type: "service.secrets.environment", title: "Secrets", recommendation: legacyAdvice },
    ] });
    const { wrapper } = await render();

    expect(wrapper.text()).toContain("Рекомендации");
    expect(wrapper.text()).toContain("замените изменяемый тег latest");
    expect(wrapper.text()).toContain(legacyAdvice);
    expect(wrapper.findAll(".app-select-option").map((option) => option.text())).toContain("Средний");
    wrapper.unmount();
  });

  it("applies the URL stack filter and keeps dropdown and URL in sync", async () => {
    const { wrapper, router } = await render();
    expect(wrapper.get(stackTrigger).text()).toContain("app");
    expect(wrapper.text()).toContain("Pin app image");
    expect(wrapper.text()).not.toContain("Pin infra image");
    await wrapper.get(stackTrigger).trigger("click");
    await wrapper.findAll("details[open] button")
      .find((button) => button.text() === "infra")!
      .trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ stack_name: "infra", keep: "value" });
    expect(wrapper.text()).toContain("Pin infra image");
    expect(wrapper.text()).not.toContain("Pin app image");
    await router.push("/recommendations?stack_name=app");
    await flushPromises();
    expect(wrapper.get(stackTrigger).text()).toContain("app");
    await wrapper.get(stackTrigger).trigger("click");
    await wrapper.findAll("details[open] button")
      .find((button) => button.text() === "All stacks")!.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query.stack_name).toBeUndefined();
    expect(wrapper.text()).toContain("Pin infra image");
    wrapper.unmount();
  });
  it("preserves a linked stack with no recommendations instead of showing unrelated items", async () => {
    const { wrapper, router } = await render("/recommendations?stack_name=empty");
    expect(wrapper.get(stackTrigger).text()).toContain("empty");
    expect(wrapper.text()).toContain("No recommendations match the selected filters.");
    expect(wrapper.find("tbody").exists()).toBe(false);
    expect(router.currentRoute.value.query.stack_name).toBe("empty");
    wrapper.unmount();
  });
  it("renders icon-led filters and supports searchable stack options", async () => {
    const { wrapper } = await render("/recommendations");
    const toggle = wrapper.get(filterToggle);
    expect(toggle.attributes("aria-expanded")).toBe("false");
    await toggle.trigger("click");
    expect(toggle.attributes("aria-expanded")).toBe("true");
    const controls = wrapper.findAll("summary");

    expect(controls.map((control) => control.attributes("aria-label"))).toEqual([
      "Filter recommendations by stack",
      "Filter recommendations by severity",
    ]);
    expect(controls.every((control) => control.find('[aria-hidden="true"] svg').exists())).toBe(true);
    expect(wrapper.get(filterToggle).text()).toBe("Filters (0)");

    await wrapper.get(stackTrigger).trigger("click");
    await wrapper.get<HTMLInputElement>('input[aria-label="Search stacks"]').setValue("infra");
    expect(wrapper.findAll("details[open] button").map((button) => button.text())).toEqual([
      "All stacks",
      "infra",
    ]);
    wrapper.unmount();
  });
  it("filters recommendations by severity and resets the selection", async () => {
    vi.mocked(fetchRecommendations).mockResolvedValue({ recommendations: [
      { ...recommendation("app"), severity: "high" }, recommendation("infra"),
    ] });
    const { wrapper } = await render("/recommendations");
    const severity = wrapper.get('summary[aria-label="Filter recommendations by severity"]');
    await severity.trigger("click");
    await wrapper.findAll("button").find((option) => option.text() === "High")!.trigger("click");
    expect(wrapper.text()).toContain("Pin app image");
    expect(wrapper.text()).not.toContain("Pin infra image");
    expect(wrapper.get(filterToggle).text()).toBe("Filters (1)");
    await severity.trigger("click");
    await wrapper.findAll("button").find((option) => option.text() === "All severities")!.trigger("click");
    expect(wrapper.text()).toContain("Pin infra image");
    expect(wrapper.get(filterToggle).text()).toBe("Filters (0)");
    wrapper.unmount();
  });
  it("closes the stack filter when clicking outside", async () => {
    const { wrapper } = await render();
    const stackFilter = wrapper.get(stackTrigger).element.closest("details")!;
    stackFilter.open = true;

    document.body.dispatchEvent(new MouseEvent("click", { bubbles: true }));

    expect(stackFilter.open).toBe(false);
    wrapper.unmount();
  });
});
