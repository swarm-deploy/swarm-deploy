import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { fetchClusterJournalEvent } from "../api/cluster";
import { journalEvents } from "../mocks/deploymentPage";
import { i18n } from "../i18n";
import DeploymentPageMockView from "./DeploymentPageMockView.vue";
const clipboard = vi.hoisted(() => ({ copyText: vi.fn(async () => undefined) }));
vi.mock("../utils/clipboard", () => clipboard);
vi.mock("../api/cluster", () => ({ fetchClusterJournalEvent: vi.fn() }));

async function render(query = "") {
  vi.mocked(fetchClusterJournalEvent).mockImplementation(async id => journalEvents.find(event => event.id === id)!);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/mock/deployment-page", component: DeploymentPageMockView },
      { path: "/deployments", name: "deployments", component: { template: "<div />" } },
      { path: "/stacks/:stack", name: "stack-details", component: { template: "<div />" } },
    ],
  });
  await router.push("/mock/deployment-page" + query);
  const wrapper = mount({ template: "<RouterView />" }, { global: { plugins: [router] } });
  await flushPromises();
  return wrapper;
}
afterEach(() => { i18n.global.locale.value = "en"; clipboard.copyText.mockClear(); });

it.each([
  { locale: "en" as const, detail: ["Attempts 2", "Changes", "Configuration"], newer: "Newer attempt", older: "Older attempt" },
  { locale: "ru" as const, detail: ["Попытки 2", "Изменения", "Конфигурация"], newer: "Более новая попытка", older: "Более ранняя попытка" },
])("keeps the existing deployment tabs and provenance in $locale", async ({ locale, detail, newer, older }) => {
  i18n.global.locale.value = locale;
  const wrapper = await render();
  expect(wrapper.find(".design-variant-bar").exists()).toBe(false);
  expect(wrapper.find(".attempt-mock-label").exists()).toBe(false);
  expect(wrapper.find(".attempt-filter").exists()).toBe(false);
  expect(wrapper.find(".attempt-context .attempt-observation").exists()).toBe(false);
  expect(wrapper.find(".attempt-main .attempt-observation").exists()).toBe(false);
  expect(wrapper.findAll('[role="tab"]').map(tab => tab.text())).toEqual(detail);
  expect(wrapper.get(".attempt-context > section:first-child").attributes("aria-labelledby")).toBe("a4-deployment-title");
  expect(wrapper.find(".attempt-main .attempt-carousel").exists()).toBe(true);
  expect(wrapper.get(".carousel-newer").attributes("aria-label")).toBe(newer);
  expect(wrapper.get(".carousel-older").attributes("aria-label")).toBe(older);
  expect(wrapper.get(".carousel-newer").attributes("disabled")).toBeDefined();
  expect(wrapper.findAll(".attempt-choice")[0].attributes("aria-pressed")).toBe("true");
  expect(wrapper.findAll(".attempt-choice")[1].attributes("aria-pressed")).toBe("false");
  expect(wrapper.find(".attempt-latest").exists()).toBe(false);
  expect(wrapper.find(".attempt-reason").exists()).toBe(false);
  expect(wrapper.get(".attempt-carousel").text()).not.toContain("init_failed");
  expect(wrapper.findAll('.attempt-tabs [role="tab"]').map(tab => tab.text())).toEqual(detail);
  expect(wrapper.text()).toContain("8c42e0");
  expect(wrapper.get(".attempt-header").text()).not.toContain("Артём");
  expect(wrapper.get(".attempt-header").text().match(/checklist/g)).toHaveLength(1);
  expect(wrapper.findAll(".attempt-header .heading-commit")).toHaveLength(1);
  await wrapper.get(".heading-commit").trigger("click");
  expect(wrapper.get(".attempt-drawer").text()).toContain("Артём");
  await wrapper.getComponent({ name: "AppDrawer" }).vm.$emit("close");
  await flushPromises();
  expect(wrapper.get(".attempt-metadata").text()).toContain("10:04:13");
  expect(wrapper.get(".attempt-metadata").text()).toContain("10:10:17");
  expect(wrapper.findAll('[data-kind="job-end"]')).toHaveLength(2);
  expect(wrapper.findAll(".execution-timeline")).toHaveLength(1);
  const times = wrapper.findAll(".timeline-clock").map(el => el.attributes("datetime"));
  expect(times).toEqual([...times].sort());
  expect(wrapper.findAll(".execution-timeline > li").map(el => el.attributes("data-kind"))).toEqual([
    "attempt-start", "job-start", "job-end", "job-start", "job-end",
    "journal", "journal", "journal", "journal", "journal", "stage", "stage", "stage", "attempt-end",
  ]);
  expect(wrapper.find(".job-unavailable").exists()).toBe(true);
  expect(wrapper.find(".attempt-log").exists()).toBe(false);
  await wrapper.get('[data-kind="job-end"] button').trigger("click");
  expect(wrapper.get(".attempt-log").text()).toContain("migrations complete");
  wrapper.unmount();
});

it("omits the carousel when the deployment has only one attempt", async () => {
  const wrapper = await render("?attempts=1");
  expect(wrapper.get("#attempt-v2-attempts-tab").text()).toBe("Attempts 1");
  expect(wrapper.find(".attempt-carousel").exists()).toBe(false);
  expect(wrapper.find(".carousel-newer").exists()).toBe(false);
  expect(wrapper.find(".carousel-older").exists()).toBe(false);
  expect(wrapper.get(".execution-timeline").attributes("aria-label")).toBe("Timeline · attempt #1");
  expect(wrapper.findAll(".execution-timeline > li")).toHaveLength(14);
  expect(wrapper.get(".attempt-metadata").text()).toContain("10:08:02");
  expect(wrapper.get(".attempt-context-id").text()).toContain("attempt-single-1");
  await wrapper.get('[data-kind="job-end"] button').trigger("click");
  expect(wrapper.get(".attempt-log").text()).toContain("migrations complete");
  expect(wrapper.get('[data-kind="journal"].timeline-record--error').text()).toContain("node draining");
  wrapper.unmount();
});

it("keeps logs and diagnostics scoped to the failed attempt", async () => {
  const wrapper = await render();
  await wrapper.get(".carousel-older").trigger("click");
  expect(wrapper.get(".carousel-older").attributes("disabled")).toBeDefined();
  expect(wrapper.get(".execution-timeline").attributes("aria-label")).toBe("Timeline · attempt #1");
  expect(wrapper.findAll(".attempt-choice")[1].attributes("aria-pressed")).toBe("true");
  expect(wrapper.get(".attempt-diagnostic").text()).toContain("init_failed");
  expect(wrapper.get(".attempt-diagnostic").text()).toContain("schema lock timeout");
  expect(wrapper.get('[data-kind="job-end"]').text()).toContain("Last 64 KiB saved");
  await wrapper.get('[data-kind="job-end"] button').trigger("click");
  expect(wrapper.get(".attempt-log").text()).toContain("lock timeout");
  expect(wrapper.find('[data-kind="journal"]').exists()).toBe(false);
  expect(wrapper.findAll(".execution-timeline > li")).toHaveLength(4);
  expect(wrapper.findAll(".execution-timeline > li.timeline-record--error")).toHaveLength(2);
  expect(wrapper.findAll(".execution-timeline > li.timeline-record--error .app-status-badge--neutral")).toHaveLength(2);
  await wrapper.get(".attempt-diagnostic button:last-child").trigger("click");
  expect(clipboard.copyText).toHaveBeenCalledWith(expect.stringContaining("schema lock timeout"));
  await wrapper.get(".carousel-newer").trigger("click");
  expect(wrapper.get(".carousel-newer").attributes("disabled")).toBeDefined();
  expect(wrapper.get(".execution-timeline").attributes("aria-label")).toBe("Timeline · attempt #2");
  expect(wrapper.find(".attempt-diagnostic").exists()).toBe(false);
  expect(wrapper.find(".attempt-log").exists()).toBe(false);
  wrapper.unmount();
});

it("preserves grouped changes, source comparison, and copyable recorded YAML", async () => {
  const wrapper = await render();
  await wrapper.get("#attempt-v2-changes-tab").trigger("click");
  expect(wrapper.findAll(".attempt-resource")).toHaveLength(2);
  expect(wrapper.get(".change-before").text()).toContain("1");
  expect(wrapper.get(".change-after").text()).toContain("2");
  expect(wrapper.get("#attempt-v2-changes-panel").text()).toContain("last successful desired snapshot");
  await wrapper.get("#attempt-v2-configuration-tab").trigger("click");
  expect(wrapper.get(".attempt-yaml pre").text()).toContain("image: example/checklist:v0.16.6");
  await wrapper.get("#attempt-v2-configuration-panel button.app-button").trigger("click");
  expect(clipboard.copyText).toHaveBeenCalledWith(expect.stringContaining("image: example/checklist:v0.16.6"));
  await wrapper.get("#attempt-v2-attempts-tab").trigger("click");
  expect(wrapper.findAll(".execution-timeline > li")).toHaveLength(14);
  const rejected = wrapper.get('[data-kind="journal"].timeline-record--error');
  expect(rejected.get(".timeline-source").text()).toBe("Node Journal");
  expect(wrapper.get('[data-kind="journal"] .timeline-source').text()).toBe("Node Journal");
  expect(wrapper.get('[data-kind="stage"] .timeline-source').text()).toBe("swarm-deploy");
  expect(rejected.get(".timeline-action").text()).toBe("Task rejected");
  expect(rejected.get(".timeline-resource").text()).toContain("worker-long-name");
  expect(rejected.text()).toContain("node draining");
  await rejected.get(".attempt-event-open").trigger("click");
  await flushPromises();
  expect(wrapper.get(".node-event-details-body").text()).toContain("worker-long-name");
  expect(fetchClusterJournalEvent).toHaveBeenLastCalledWith(journalEvents[2].id);
  expect(wrapper.find(".attempt-filter input").exists()).toBe(false);
  wrapper.unmount();
});

it("keeps investigation and operations views available by route", async () => {
  const wrapper = await render("?variant=investigation");
  expect(wrapper.get(".design-timeline").text()).toContain("task reject");
  expect(wrapper.get(".design-evidence .design-log").text()).toContain("migrations complete");
  await wrapper.get('#design-table-tab').trigger("click");
  await flushPromises();
  await wrapper.get(".design-filter input").setValue(true);
  expect(wrapper.findAll(".design-table-main .design-table-content")[1].findAll("tbody tr")).toHaveLength(1);
  wrapper.unmount();
});
