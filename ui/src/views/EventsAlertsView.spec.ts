import { SwarmUI } from "@swarm-deploy/uikit/source/plugin";
import { DOMWrapper, enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import { createMemoryHistory, createRouter } from "vue-router";
import { afterEach, afterAll, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

import { fetchAlerts, fetchEventFilters, fetchEvents } from "../api/overview";
import type { Alert } from "../api/types";
import { i18n } from "../i18n";
import EventsAlertsView from "./EventsAlertsView.vue";

vi.mock("../api/overview", () => ({ fetchEvents: vi.fn(), fetchEventFilters: vi.fn(), fetchAlerts: vi.fn() }));

const activeAlert: Alert = {
  id: "active-incident",
  fingerprint: "node:worker",
  kind: "node_disconnected",
  resourceType: "node",
  resourceId: "worker",
  status: "open",
  title: "Node disconnected",
  message: "Worker is unavailable",
  occurrences: 1,
  openedAt: "2026-10-10T11:00:00Z",
  updatedAt: "2026-10-10T11:00:00Z",
  openEventId: "open-event",
  latestEventId: "latest-event",
};

const resolvedAlert: Alert = {
  ...activeAlert,
  id: "resolved-incident",
  fingerprint: "service:app/api",
  status: "resolved",
  kind: "service_drift",
  resourceType: "service",
  resourceId: "app/api",
  title: "Service drift detected",
  message: "Service image differs from the manifest",
  resolvedAt: "2026-10-10T12:00:00Z",
  resolution: { reason: "recovered", message: "Service recovered", eventId: "recovery" },
};

enableAutoUnmount(afterEach);
beforeAll(() => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {},
  }));
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
});
afterAll(() => vi.unstubAllGlobals());

async function mountView(path = "/events") {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/events", component: EventsAlertsView }],
  });
  await router.push(path);
  await router.isReady();
  const wrapper = mount(EventsAlertsView, { attachTo: document.body, global: { plugins: [router, SwarmUI] } });
  await flushPromises();
  return { wrapper, router };
}

function tab(wrapper: ReturnType<typeof mount>, label: string) {
  return wrapper.findAll('[role="tab"]').find((item) => item.text() === label)!;
}

function panel(wrapper: ReturnType<typeof mount>, label: string) {
  const panelId = tab(wrapper, label).attributes("aria-controls");
  return wrapper.get(`[role="tabpanel"][id="${panelId}"]`);
}

function alertFilter(wrapper: ReturnType<typeof mount>, name: string) {
  return wrapper.get(`[role="combobox"][aria-label="Filter alerts by ${name}"]`);
}

async function chooseAlertFilter(wrapper: ReturnType<typeof mount>, name: string, value: string, search?: string) {
  const control = alertFilter(wrapper, name);
  await control.trigger("click");
  if (search !== undefined) {
    const input = document.querySelector<HTMLInputElement>('[role="searchbox"][aria-label="Search resources"]')!;
    expect(input.value).toBe("");
    await new DOMWrapper(input).setValue(search);
  }
  const list = document.getElementById(control.attributes("aria-controls")!);
  if (!list) throw new Error(`The ${name} filter has no listbox`);
  const options = Array.from(list.querySelectorAll<HTMLElement>('[role="option"]'));
  if (search) expect(options.map((option) => option.textContent)).toEqual(["All resources", value]);
  const option = options.find((item) => item.textContent === value);
  if (!option) throw new Error(`Missing ${name} option ${value}`);
  await new DOMWrapper(option).trigger("mousedown");
  await vi.waitFor(() => expect(control.attributes("aria-expanded")).toBe("false"));
}

function filter(wrapper: ReturnType<typeof mount>, label: string) {
  return wrapper.get<HTMLDetailsElement>(`details:has(> summary[aria-label="Filter ${label}"])`);
}

describe("Events & Alerts", () => {
  it("loads alerts for the linked stack and retains the stack navigation", async () => {
    vi.mocked(fetchAlerts).mockImplementation(async (options = {}) => ({ alerts: options.stack === "app" ? [{ ...activeAlert, resourceType: "stack", resourceId: "app" }] : [activeAlert] }));
    const { wrapper, router } = await mountView("/events?tab=alerts&stack_name=app&keep=value");
    expect(fetchAlerts).toHaveBeenLastCalledWith({ stack: "app" });
    expect(wrapper.get(".alerts-page header").text()).toContain("Stack: app");
    await router.push("/events?tab=alerts&stack_name=other&keep=value");
    await flushPromises();
    expect(fetchAlerts).toHaveBeenLastCalledWith({ stack: "other" });
    await wrapper.get(".alerts-page header .meta button").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ tab: "alerts", keep: "value" });
    expect(fetchAlerts).toHaveBeenLastCalledWith({});
  });

  beforeEach(() => {
    vi.mocked(fetchEventFilters).mockResolvedValue({ stacks: [], services: [] });
    vi.mocked(fetchEvents).mockReset();
    vi.mocked(fetchEvents).mockResolvedValue({ events: [{
      id: "fact",
      type: "NodeJoined",
      severity: "info",
      category: "swarm",
      created_at: "2026-10-10T10:00:00Z",
      message: "Worker joined",
    }] });
    vi.mocked(fetchAlerts).mockReset();
    vi.mocked(fetchAlerts).mockResolvedValue({ alerts: [activeAlert, resolvedAlert] });
  });

  afterEach(() => { i18n.global.locale.value = "en"; });

  it("translates the standard node diagnostic in the alert list", async () => {
    i18n.global.locale.value = "ru";
    vi.mocked(fetchAlerts).mockResolvedValue({ alerts: [{ ...activeAlert, message: "Swarm node is not ready" }] });
    const { wrapper } = await mountView();
    expect(wrapper.get(".alerts-message").text()).toBe("Узел Swarm не готов к работе");
  });

  it("shows all alerts by default and sorts by the displayed timestamp", async () => {
    const { wrapper, router } = await mountView();

    expect(wrapper.find("h2").text()).toBe("Events & Alerts");
    expect(tab(wrapper, "Alerts").attributes("aria-selected")).toBe("true");
    expect(tab(wrapper, "Events").attributes("aria-selected")).toBe("false");
    expect(panel(wrapper, "Alerts").isVisible()).toBe(true);
    expect(panel(wrapper, "Events").isVisible()).toBe(false);
    expect(router.currentRoute.value.query.tab).toBeUndefined();
    expect(fetchAlerts).toHaveBeenCalledWith({});
    expect(wrapper.findAll(".alerts-table thead th").map((column) => column.text()))
      .toEqual(["Alert", "Status", "Resource", "Updated ↓", "Occurrences"]);
    expect(wrapper.get(".app-table-sort").text()).toContain("Updated");
    expect(wrapper.findAll(".alerts-table thead th")[3].attributes("aria-sort")).toBe("descending");
    expect(wrapper.findAll(".alerts-title").map((title) => title.text()))
      .toEqual(["Service drift detected", "Node disconnected"]);
    expect(wrapper.get(".alerts-table").text()).not.toContain("Service recovered");
    await wrapper.get(".alerts-table .app-table-sort").trigger("click");
    expect(wrapper.findAll(".alerts-table thead th")[3].attributes("aria-sort")).toBe("ascending");
    expect(wrapper.findAll(".alerts-title").map((title) => title.text()))
      .toEqual(["Node disconnected", "Service drift detected"]);
    expect(wrapper.findAll("h2")).toHaveLength(1);
  });

  it("switches tabs and synchronizes the URL without dropping other query parameters", async () => {
    const { wrapper, router } = await mountView("/events?severity=warn&alert_id=active-incident#activity");

    await tab(wrapper, "Events").trigger("click");
    await flushPromises();

    expect(router.currentRoute.value.query).toEqual({ tab: "events", severity: "warn" });
    expect(router.currentRoute.value.hash).toBe("#activity");
    expect(tab(wrapper, "Events").attributes("aria-selected")).toBe("true");
    expect(panel(wrapper, "Events").isVisible()).toBe(true);
    expect(wrapper.find(".events-table").text()).toContain("Worker joined");

    await tab(wrapper, "Alerts").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toMatchObject({ tab: "alerts", severity: "warn" });
  });

  it("opens direct event links and defaults invalid tab values to Alerts", async () => {
    const eventsView = await mountView("/events?tab=events");
    expect(tab(eventsView.wrapper, "Events").attributes("aria-selected")).toBe("true");
    eventsView.wrapper.unmount();

    const invalidView = await mountView("/events?tab=unknown");
    expect(tab(invalidView.wrapper, "Alerts").attributes("aria-selected")).toBe("true");
  });

  it("searches resources, combines filters and links to the selected alert", async () => {
    const { wrapper, router } = await mountView("/events?severity=warn");
    await chooseAlertFilter(wrapper, "status", "Active");
    expect(wrapper.findAll(".alerts-title").map((title) => title.text())).toEqual(["Node disconnected"]);
    await chooseAlertFilter(wrapper, "status", "Resolved");
    expect(wrapper.findAll(".alerts-title").map((title) => title.text())).toEqual(["Service drift detected"]);

    await chooseAlertFilter(wrapper, "type", "node disconnected");
    expect(wrapper.text()).toContain("No alerts match the selected filters.");
    await chooseAlertFilter(wrapper, "type", "service drift");
    await chooseAlertFilter(wrapper, "resource", "worker (node)", "WORKER");
    expect(wrapper.text()).toContain("No alerts match the selected filters.");
    await chooseAlertFilter(wrapper, "resource", "app/api (service)", "");
    expect(wrapper.findAll(".alerts-title").map((title) => title.text())).toEqual(["Service drift detected"]);

    const detailsURL = "/events?severity=warn&tab=alerts&alert_id=resolved-incident";
    expect(wrapper.get("a.alerts-title").attributes("href")).toBe(detailsURL);
    await wrapper.get(".alerts-table .alerts-row").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe(detailsURL);
  });

  it("preserves filters in both tabs across tab switches", async () => {
    const { wrapper, router } = await mountView();
    const severity = filter(wrapper, "events by severity");
    await chooseAlertFilter(wrapper, "status", "Resolved");
    await chooseAlertFilter(wrapper, "resource", "app/api (service)");
    await tab(wrapper, "Events").trigger("click");
    await flushPromises();

    await severity.findAll("button").find((button) => button.text() === "Error")!.trigger("click");
    await flushPromises();
    const typeOption = wrapper
      .findAll(".events-type-filter .app-select-option")
      .find((item) => item.find(".app-select-option-label").text() === "NodeJoined")!;
    await typeOption.find("input").setValue(true);
    await flushPromises();

    expect(router.currentRoute.value.query).toMatchObject({
      tab: "events",
      severity: "error",
      types: ["NodeJoined"],
    });

    await tab(wrapper, "Alerts").trigger("click");
    await tab(wrapper, "Events").trigger("click");
    await flushPromises();

    expect(severity.get("button[aria-pressed=true]").text()).toBe("Error");
    expect((typeOption.find("input").element as HTMLInputElement).checked).toBe(true);

    await tab(wrapper, "Alerts").trigger("click");
    await flushPromises();
    expect(alertFilter(wrapper, "status").text()).toBe("Resolved");
    expect(alertFilter(wrapper, "resource").text()).toBe("app/api (service)");
    expect(fetchAlerts).toHaveBeenCalledTimes(1);
  });
});
