import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { fetchGraph } from "../api/graph";
import type { GraphNode } from "../api/types";
import { i18n } from "../i18n";
import GraphView from "./GraphView.vue";
import { buildGraph, focusLayout, mapLayout } from "./serviceGraph";

vi.mock("../api/graph", () => ({ fetchGraph: vi.fn() }));

function service(name: string, ...depends: string[]): GraphNode {
  return { name, depends, kind: "application", endpoints: [] };
}

const sample = [
  service("web", "api"),
  { ...service("api", "db", "cache"), endpoints: ["example.org"] },
  service("cache", "db"),
  service("db"),
  service("batch"),
];

afterEach(() => {
  i18n.global.locale.value = "en";
  vi.resetAllMocks();
});

describe("service graph layout", () => {
  it("places dependencies left to right regardless of name or kind and keeps isolated nodes visible", () => {
    const graph = buildGraph([service("z", "b", " b ", "missing"), service("b", "a"), service("a"), service("job")]);
    const map = mapLayout(graph);
    const x = (name: string) => map.nodes.find(node => node.name === name)!.x;
    expect(x("z")).toBeLessThan(x("b"));
    expect(x("b")).toBeLessThan(x("a"));
    expect(map.routes.size).toBe(2);
    expect(map.nodes).toHaveLength(4);
    const isolated = focusLayout(graph, graph.services.get("job")!, false);
    expect(isolated.nodes.map(node => node.name)).toEqual(["job"]);
    expect(isolated.edges).toEqual([]);
  });

  it("keeps both directions of cycles and one card per service on desktop and mobile", () => {
    const graph = buildGraph([service("a", "b"), service("b", "a", "c"), service("c", "a")]);
    const selected = graph.services.get("a")!;
    expect(mapLayout(graph).routes.size).toBe(4);
    for (const vertical of [true, false]) {
      const layout = focusLayout(graph, selected, vertical);
      expect(layout.nodes.map(n => n.name).sort()).toEqual(["a", "b", "c"]);
      expect(layout.edges).toHaveLength(3);
      for (const a of layout.nodes) {
        for (const b of layout.nodes) {
          if (a === b) continue;
          expect(Math.abs(a.x - b.x) >= a.width || a.y + a.height <= b.y || b.y + b.height <= a.y).toBe(true);
        }
      }
    }
  });
});

describe("GraphView", () => {
  it.each([
    ["en", "Map", "Focus", "Find service or endpoint", "Fit to view"],
    ["ru", "Карта", "Фокус", "Найти сервис или адрес", "Вписать"],
  ] as const)("navigates direct dependencies, searches all services and keeps selection in %s", async (locale, map, focus, search, fit) => {
    i18n.global.locale.value = locale;
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: sample });
    const view = mount(GraphView);
    await flushPromises();

    const tabs = view.findAll('[role="tab"]');
    expect(tabs.map(tab => tab.text())).toEqual([map, focus]);
    expect(view.get(".graph-search summary").attributes("aria-label")).toBe(search);
    expect(view.get(".zoom").text()).toContain(fit);
    expect(view.findAll(".graph-node")).toHaveLength(5);
    await tabs[1].trigger("click");
    expect(view.findAll(".graph-node")).toHaveLength(4);
    expect(view.findAll(".graph-stage .edge-hit")).toHaveLength(3);
    expect(view.get('[data-name="web"]').classes()).toContain("incoming");
    expect(view.get('[data-name="db"]').classes()).toContain("outgoing");
    await view.get('[data-name="web"]').trigger("click");
    expect(view.findAll(".graph-node")).toHaveLength(2);
    expect(view.get(".graph-inspector h3").text()).toBe("web");
    expect(view.find(".graph-tools .app-button").exists()).toBe(false);
    await view.get(".graph-inspector .peer").trigger("click");
    expect(view.get(".graph-inspector h3").text()).toBe("api");
    await view.get('.graph-search input[type="search"]').setValue("batch");
    await view.get(".app-select-option").trigger("click");
    expect(view.findAll(".graph-node")).toHaveLength(1);
    await view.get('.graph-search input[type="search"]').setValue("example.org");
    await view.get(".app-select-option").trigger("click");
    await tabs[0].trigger("click");
    expect(view.get('.graph-node[aria-pressed="true"]').attributes("data-name")).toBe("api");
    expect(fetchGraph).toHaveBeenCalledTimes(1);
    view.unmount();
  });

  it("opens either end of a dependency and focuses a selected service on a second click", async () => {
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: sample });
    const view = mount(GraphView);
    await flushPromises();
    await view.get(".edge-hit").trigger("click");
    const endpoints = view.findAll(".edge-info button");
    expect(endpoints.slice(0, 2).map(button => button.text())).toEqual(["web", "api"]);
    await endpoints[0].trigger("click");
    expect(view.get(".graph-inspector h3").text()).toBe("web");
    await view.get('[data-name="web"]').trigger("click");
    expect(view.get('[role="tab"][aria-selected="true"]').text()).toBe("Focus");
    expect(view.findAll(".graph-node")).toHaveLength(2);
    view.unmount();
  });

  it("preserves the graph on a failed reload and handles a removed selection and an empty catalog", async () => {
    vi.mocked(fetchGraph)
      .mockResolvedValueOnce({ nodes: sample })
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce({ nodes: [service("job")] })
      .mockResolvedValueOnce({ nodes: [] });
    const view = mount(GraphView);
    const reload = async () => {
      await view.get(".services-header .app-button--primary").trigger("click");
      await flushPromises();
    };
    await flushPromises();
    await reload();
    expect(view.get('[role="alert"]').text()).toContain("offline");
    expect(view.get(".graph-inspector h3").text()).toBe("api");
    await reload();
    expect(view.get(".graph-inspector h3").text()).toBe("job");
    await reload();
    expect(view.find(".graph-node").exists()).toBe(false);
    expect(view.get(".services-empty").text()).toContain("No services");
    view.unmount();
  });
});
