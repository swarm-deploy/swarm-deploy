import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";
import { fetchGraph } from "../api/graph";
import type { GraphNode } from "../api/types";
import { i18n } from "../i18n";
import { copyText } from "@swarm-deploy/uikit/source";
import { triggerBlobDownload } from "../utils/download";
import GraphView from "./GraphView.vue";
import { buildGraph, focusLayout, mapLayout } from "./serviceGraph";

vi.mock("../api/graph", () => ({ fetchGraph: vi.fn() }));
vi.mock(import("@swarm-deploy/uikit/source"), async (importOriginal) => ({
  ...await importOriginal(), copyText: vi.fn(),
}));
vi.mock("../utils/download", () => ({ triggerBlobDownload: vi.fn() }));
enableAutoUnmount(afterEach);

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
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});

async function openExport(view: VueWrapper) {
  await view.get(".app-action-menu summary").trigger("click");
  return view.findAll(".app-action-menu-items button");
}

function mountGraph(attachTo?: HTMLElement) {
  return mount(GraphView, { attachTo, global: { stubs: { RouterLink: true } } });
}

async function exportXml(view: VueWrapper) {
  await (await openExport(view))[1].trigger("click");
  const [blob, name] = vi.mocked(triggerBlobDownload).mock.lastCall!;
  expect(name).toMatch(/^dependency-graph-\d{4}-\d{2}-\d{2}-\d{4}\.drawio$/);
  const xml = new DOMParser().parseFromString(await blob.text(), "application/xml");
  expect(xml.querySelector("parsererror")).toBeNull();
  const vertices = new Map([...xml.querySelectorAll('mxCell[vertex="1"]')].map(cell => {
    const label = new DOMParser().parseFromString(cell.getAttribute("value")!, "text/html");
    return [label.querySelector("b")!.textContent, cell];
  }));
  const namesById = new Map([...vertices].map(([label, cell]) => [cell.id, label]));
  const arrows = [...xml.querySelectorAll('mxCell[edge="1"]')];
  const dependencies = arrows.map(edge =>
    [namesById.get(edge.getAttribute("source")!), namesById.get(edge.getAttribute("target")!)].join(" → "),
  );
  return { vertices, arrows, dependencies };
}

describe("service graph layout", () => {
  it("places dependencies left to right regardless of name or kind and keeps isolated nodes visible", () => {
    const graph = buildGraph([service("z", "b", " b ", "missing"), service("b", "a"), service("a"), service("job")]);
    const map = mapLayout(graph);
    const x = (name: string) => map.nodes.find(node => node.name === name)!.x;
    expect(x("z")).toBeLessThan(x("b"));
    expect(x("b")).toBeLessThan(x("a"));
    expect(graph.services.get("b")?.incoming).toEqual(["z"]);
    expect(graph.services.get("b")?.depends).toEqual(["a"]);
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
    const view = mountGraph();
    await flushPromises();

    const tabs = view.findAll('[role="tab"]');
    expect(tabs.map(tab => tab.text())).toEqual([map, focus]);
    expect(view.get(".graph-search summary").attributes("aria-label")).toBe(search);
    expect(view.get(".zoom").text()).toContain(fit);
    expect(view.findAll(".graph-node")).toHaveLength(5);
    await tabs[1].trigger("click");
    expect(view.findAll(".graph-node")).toHaveLength(4);
    expect(view.findAll(".graph-stage .edge-hit")).toHaveLength(3);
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
  });

  it("opens either end of a dependency and focuses a selected service on a second click", async () => {
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: sample });
    const view = mountGraph();
    await flushPromises();
    await view.get(".edge-hit").trigger("click");
    const endpoints = view.findAll(".edge-info button");
    expect(endpoints.slice(0, 2).map(button => button.text())).toEqual(["web", "api"]);
    await endpoints[0].trigger("click");
    expect(view.get(".graph-inspector h3").text()).toBe("web");
    await view.get('[data-name="web"]').trigger("click");
    expect(view.get('[role="tab"][aria-selected="true"]').text()).toBe("Focus");
    expect(view.findAll(".graph-node")).toHaveLength(2);
  });

  it("preserves the graph on a failed reload and handles a removed selection and an empty catalog", async () => {
    vi.mocked(fetchGraph)
      .mockResolvedValueOnce({ nodes: sample })
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce({ nodes: [service("job")] })
      .mockResolvedValueOnce({ nodes: [] });
    const view = mountGraph();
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
  });

  it("exports the whole map with drag positions, then exports only direct connections in focus", async () => {
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: sample });
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(600);
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(400);
    const view = mountGraph();
    await flushPromises();
    const before = await exportXml(view);
    expect([...before.vertices.keys()].sort()).toEqual(["api", "batch", "cache", "db", "web"]);
    expect(before.dependencies).toEqual(["web → api", "api → db", "api → cache", "cache → db"]);
    expect(before.arrows.every(arrow => arrow.querySelector("mxPoint"))).toBe(true);

    const api = view.get<HTMLButtonElement>('[data-name="api"]');
    const startX = api.element.style.left;
    api.element.setPointerCapture = vi.fn();
    for (const [type, clientX] of [["pointerdown", 10], ["pointermove", 80], ["pointerup", 80]] as const) {
      api.element.dispatchEvent(new PointerEvent(type, {
        pointerId: 1, pointerType: "mouse", clientX, clientY: 10, button: 0, bubbles: true,
      }));
      await nextTick();
    }
    expect(api.element.style.left).not.toBe(startX);

    await view.get('.zoom button[aria-label="Zoom in"]').trigger("click");
    const transform = view.get(".graph-stage").attributes("style");
    const moved = await exportXml(view);
    expect(moved.vertices.get("api")?.querySelector("mxGeometry")?.getAttribute("x"))
      .toBe(String(parseFloat(api.element.style.left)));
    expect(moved.arrows.map(arrow => Boolean(arrow.querySelector("mxPoint")))).toEqual([false, false, false, true]);
    expect(view.get(".graph-stage").attributes("style")).toBe(transform);
    expect(api.attributes("aria-pressed")).toBe("true");

    await view.findAll('[role="tab"]')[1].trigger("click");
    const focus = await exportXml(view);
    expect([...focus.vertices.keys()].sort()).toEqual(["api", "cache", "db", "web"]);
    expect(focus.dependencies).toEqual(["web → api", "api → db", "api → cache"]);
    const graph = buildGraph(sample);
    const focusApi = focusLayout(graph, graph.services.get("api")!, true).nodes.find(node => node.name === "api")!;
    const focusedGeometry = focus.vertices.get("api")!.querySelector("mxGeometry")!;
    expect([Number(focusedGeometry.getAttribute("x")), Number(focusedGeometry.getAttribute("y"))])
      .toEqual([focusApi.x, focusApi.y]);
    expect(focus.arrows.every(arrow => arrow.querySelector("mxPoint"))).toBe(true);
    await view.get('.graph-search input[type="search"]').setValue("batch");
    await view.get(".app-select-option").trigger("click");
    const batch = await exportXml(view);
    expect([...batch.vertices.keys()]).toEqual(["batch"]);
    expect(batch.arrows).toHaveLength(0);
    expect(fetchGraph).toHaveBeenCalledOnce();
  });

  it.each([
    ["en", "Export", ["Download PNG", "Download draw.io (.drawio)", "Download Mermaid (.mmd)", "Copy Mermaid"],
      "Mermaid copied to the clipboard."],
    ["ru", "Экспорт", ["Скачать PNG", "Скачать draw.io (.drawio)", "Скачать Mermaid (.mmd)", "Скопировать Mermaid"],
      "Mermaid скопирован в буфер обмена."],
  ] as const)("downloads the same Mermaid text it copies in %s", async (locale, title, labels, copied) => {
    i18n.global.locale.value = locale;
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: sample });
    vi.mocked(copyText).mockResolvedValue(true);
    const view = mountGraph(document.body);
    await flushPromises();
    const trigger = view.get(".app-action-menu summary");
    expect(trigger.attributes("aria-label")).toBe(title);
    expect(trigger.text()).toContain(title);
    const actions = await openExport(view);
    expect(actions.map(action => action.text())).toEqual(labels);
    await actions[2].trigger("click");
    expect(document.activeElement).toBe(trigger.element);
    expect(view.get<HTMLDetailsElement>(".app-action-menu").element.open).toBe(false);
    const [blob, name] = vi.mocked(triggerBlobDownload).mock.lastCall!;
    expect(name).toMatch(/\.mmd$/);
    const source = await blob.text();
    expect(source).toMatch(/^flowchart LR\n/);
    expect(source.match(/\["/g)).toHaveLength(5);
    expect(source.split("\n").filter(line => line.includes(" --> "))).toHaveLength(4);
    await (await openExport(view))[3].trigger("click");
    await flushPromises();
    expect(copyText).toHaveBeenCalledWith(source);
    const notice = document.body.querySelector('.app-notice--floating[role="status"]')!;
    expect(notice.parentElement).toBe(document.body);
    expect(notice.querySelector("strong")?.textContent).toBe(copied);
    notice.querySelector("button")!.click();
    await nextTick();
    expect(document.body.contains(notice)).toBe(false);
    expect(document.activeElement).toBe(trigger.element);
    expect(fetchGraph).toHaveBeenCalledOnce();
  });

  it("reports failed copies and downloads, allows retry, and blocks reentry during an export", async () => {
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: sample });
    let finishCopy!: (result: boolean) => void;
    vi.mocked(copyText)
      .mockImplementationOnce(() => new Promise(resolve => { finishCopy = resolve; }))
      .mockRejectedValueOnce(new Error("blocked"))
      .mockResolvedValueOnce(true);
    vi.mocked(triggerBlobDownload).mockImplementationOnce(() => { throw new Error("downloads blocked"); });
    const view = mountGraph();
    await flushPromises();
    await (await openExport(view))[3].trigger("click");
    const trigger = view.get(".app-action-menu summary");
    expect(trigger.attributes("aria-disabled")).toBe("true");
    await trigger.trigger("click");
    expect(view.get<HTMLDetailsElement>(".app-action-menu").element.open).toBe(false);
    expect(copyText).toHaveBeenCalledOnce();
    finishCopy(false);
    await flushPromises();
    expect(view.get('[role="alert"]').text()).toContain("Could not copy Mermaid");
    await (await openExport(view))[3].trigger("click");
    await flushPromises();
    expect(view.get('[role="alert"]').text()).toContain("Could not copy Mermaid");
    await (await openExport(view))[3].trigger("click");
    await flushPromises();
    expect(view.find('[role="alert"]').exists()).toBe(false);
    await (await openExport(view))[2].trigger("click");
    expect(view.get('[role="alert"]').text()).toContain("downloads blocked");
    await (await openExport(view))[2].trigger("click");
    expect(view.find('[role="alert"]').exists()).toBe(false);
    expect(triggerBlobDownload).toHaveBeenCalledTimes(2);
  });

  it("keeps the existing PNG renderer and endpoint list", async () => {
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: sample });
    const context = {
      scale: vi.fn(), fillRect: vi.fn(), fillText: vi.fn(), roundRect: vi.fn(),
      stroke: vi.fn(), fill: vi.fn(), save: vi.fn(), translate: vi.fn(),
      rotate: vi.fn(), restore: vi.fn(), beginPath: vi.fn(),
    };
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(context as unknown as CanvasRenderingContext2D);
    vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(callback =>
      callback(new Blob(["png"], { type: "image/png" })),
    );
    vi.stubGlobal("Path2D", class {});
    vi.spyOn(document, "createElementNS").mockImplementation(function (namespace, name) {
      const element = Document.prototype.createElementNS.call(document, namespace, name);
      if (name === "path") Object.assign(element, {
        getTotalLength: () => 10,
        getPointAtLength: (x: number) => ({ x, y: 0 }),
      });
      return element;
    });
    const view = mountGraph();
    await flushPromises();
    await (await openExport(view))[0].trigger("click");
    await flushPromises();
    expect(context.roundRect).toHaveBeenCalledTimes(5);
    expect(context.fillText).toHaveBeenCalledWith("api   example.org", 24, expect.any(Number), expect.any(Number));
    const [blob, name] = vi.mocked(triggerBlobDownload).mock.lastCall!;
    expect(blob.type).toBe("image/png");
    expect(name).toMatch(/\.png$/);
    expect(fetchGraph).toHaveBeenCalledOnce();
  });

  it("disables export while loading the first scene and when the graph is empty", async () => {
    vi.mocked(fetchGraph).mockResolvedValue({ nodes: [] });
    const view = mountGraph();
    const trigger = view.get(".app-action-menu summary");
    expect(trigger.attributes("aria-disabled")).toBe("true");
    await flushPromises();
    await trigger.trigger("click");
    expect(trigger.attributes("aria-disabled")).toBe("true");
    expect(view.get<HTMLDetailsElement>(".app-action-menu").element.open).toBe(false);
    expect(triggerBlobDownload).not.toHaveBeenCalled();
    expect(copyText).not.toHaveBeenCalled();
  });
});
