import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, expect, it } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { i18n } from "../i18n";
import DeploymentPageMockView from "./DeploymentPageMockView.vue";

async function render() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/mock/deployment-page", component: DeploymentPageMockView },
      {
        path: "/deployments",
        name: "deployments",
        component: { template: "<div />" },
      },
      {
        path: "/stacks/:stack",
        name: "stack-details",
        component: { template: "<div />" },
      },
    ],
  });
  await router.push("/mock/deployment-page");
  const wrapper = mount(
    { template: "<RouterView />" },
    { global: { plugins: [router] } },
  );
  await flushPromises();
  return wrapper;
}

afterEach(() => {
  i18n.global.locale.value = "en";
});

it.each([
  {
    locale: "en" as const,
    labels: ["A · Attempts", "B · Investigation", "C · Operations table"],
  },
  {
    locale: "ru" as const,
    labels: ["A · Попытки", "B · Расследование", "C · Операционная таблица"],
  },
])(
  "shows all mock layouts and commit provenance in $locale",
  async ({ locale, labels }) => {
    i18n.global.locale.value = locale;
    const wrapper = await render();
    expect(wrapper.findAll('[role="tab"]')).toHaveLength(3);
    expect(wrapper.findAll('[role="tab"]').map((tab) => tab.text())).toEqual(
      labels,
    );
    expect(wrapper.text()).toContain("8c42e0");
    expect(wrapper.text()).toContain("Артём");
    expect(wrapper.get(".design-log").text()).toContain("migrations complete");
    wrapper.unmount();
  },
);

it("keeps Init Job logs on the failed attempt and does not invent service events", async () => {
  const wrapper = await render();
  await wrapper.findAll(".design-attempt-choice")[1].trigger("click");
  expect(wrapper.get(".design-main").text()).toContain("Attempt #1");
  expect(wrapper.get(".design-log").text()).toContain("lock timeout");
  expect(wrapper.get(".design-job").text()).toContain("Last 64 KiB saved");
  expect(wrapper.find(".design-event-table").exists()).toBe(false);
  wrapper.unmount();
});

it("switches to the investigation and operations views with journal evidence", async () => {
  const wrapper = await render();
  await wrapper.findAll('[role="tab"]')[1].trigger("click");
  await flushPromises();
  expect(wrapper.get(".design-timeline").text()).toContain("task reject");
  expect(wrapper.get(".design-evidence .design-log").text()).toContain(
    "migrations complete",
  );
  await wrapper.findAll('[role="tab"]')[2].trigger("click");
  await flushPromises();
  await wrapper.get(".design-filter input").setValue(true);
  expect(
    wrapper
      .findAll(".design-table-main .design-table-content")[1]
      .findAll("tbody tr"),
  ).toHaveLength(1);
  wrapper.unmount();
});
