import { describe, expect, it } from "vitest";
import { graphExportFileName, serializeDrawio, serializeMermaid } from "./graphExport";
import { buildGraph, mapLayout } from "./serviceGraph";

describe("graph export formats", () => {
  const specialName = 'api ["<img src=x>"] & #34; ` / 🚀 БД';
  const otherName = "end";
  const scene = mapLayout(buildGraph([
    { name: specialName, kind: "application", depends: [otherName], endpoints: [] },
    { name: otherName, kind: "application", depends: [specialName], endpoints: [] },
    { name: "isolated", kind: "application", depends: [], endpoints: [] },
  ]));
  const snapshot = {
    nodes: scene.nodes,
    edges: scene.edges.map(edge => ({ ...edge, points: scene.routes.get(edge) })),
  };

  it("writes editable draw.io cells, literal labels and attached arrows in both directions", () => {
    const xml = new DOMParser().parseFromString(serializeDrawio(snapshot), "application/xml");
    expect(xml.querySelector("parsererror")).toBeNull();
    expect(xml.querySelectorAll("mxfile > diagram")).toHaveLength(1);
    const root = xml.querySelector("mxfile > diagram > mxGraphModel > root")!;
    const cells = [...root.querySelectorAll("mxCell")];
    expect(new Set(cells.map(cell => cell.id)).size).toBe(cells.length);
    expect(root.querySelector('mxCell[id="1"]')?.getAttribute("parent")).toBe("0");

    const vertices = [...root.querySelectorAll('mxCell[vertex="1"]')];
    const labels = vertices.map(cell => new DOMParser().parseFromString(cell.getAttribute("value")!, "text/html"));
    expect(labels.map(label => label.querySelector("b")?.textContent)).toEqual(scene.nodes.map(node => node.name));
    expect(labels.every(label => label.querySelector("span")?.textContent && !label.querySelector("img"))).toBe(true);
    expect(vertices.map(cell => {
      const box = cell.querySelector("mxGeometry")!;
      return ["x", "y", "width", "height"].map(key => Number(box.getAttribute(key)));
    })).toEqual(scene.nodes.map(({ x, y, width, height }) => [x, y, width, height]));

    const ids = new Map(scene.nodes.map(({ name }, index) => [name, vertices[index].id]));
    const arrows = [...root.querySelectorAll('mxCell[edge="1"]')];
    expect(arrows.map(edge => [edge.getAttribute("source"), edge.getAttribute("target")])).toEqual([
      [ids.get(specialName), ids.get(otherName)],
      [ids.get(otherName), ids.get(specialName)],
    ]);
    expect(arrows.map(edge => [...edge.querySelectorAll('Array[as="points"] mxPoint')].map(point => ({
      x: Number(point.getAttribute("x")), y: Number(point.getAttribute("y")),
    })))).toEqual(snapshot.edges.map(edge => edge.points!.slice(1, -1)));
  });

  it("writes deterministic Mermaid with one quoted declaration per service and both arrows", () => {
    const source = serializeMermaid(snapshot);
    expect(serializeMermaid(snapshot)).toBe(source);
    const [header, ...lines] = source.trimEnd().split("\n");
    expect(header).toBe("flowchart LR");
    const ids = new Map(lines.slice(0, 3).map(line => {
      const [, id, label] = /^  (service_\d+)\["([^"]*)"\]$/.exec(line)!;
      return [label.replace(/#(\d+);/g, (_, code) => String.fromCodePoint(Number(code))), id];
    }));
    expect([...ids.keys()].sort()).toEqual([specialName, otherName, "isolated"].sort());
    expect(lines.slice(3)).toEqual([
      `  ${ids.get(specialName)} --> ${ids.get(otherName)}`,
      `  ${ids.get(otherName)} --> ${ids.get(specialName)}`,
    ]);
  });

  it.each(["png", "drawio", "mmd"] as const)("uses the graph timestamp for a %s filename", extension => {
    expect(graphExportFileName(extension)).toMatch(new RegExp(`^dependency-graph-\\d{4}-\\d{2}-\\d{2}-\\d{4}\\.${extension}$`));
  });
});
