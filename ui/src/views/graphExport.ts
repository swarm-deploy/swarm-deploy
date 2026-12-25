import { enumLabel } from "../i18n";
import type { Box, Edge, Point } from "./serviceGraph";

type ExportScene = {
  nodes: readonly Box[];
  edges: readonly (Edge & { points?: Point[] })[];
};

function graphIds(nodes: ExportScene["nodes"]) {
  return new Map(nodes.map((node, index) => [node.name, `service_${index + 1}`]));
}

function xmlText(value: string) {
  return value
    .replace(/[^\u0009\u000A\u000D\u0020-\uD7FF\uE000-\uFFFD\u{10000}-\u{10FFFF}]/gu, "\uFFFD")
    .replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

export function serializeDrawio({ nodes, edges }: ExportScene) {
  const ids = graphIds(nodes);
  const vertexStyle = "rounded=1;arcSize=12;whiteSpace=wrap;html=1;align=left;spacingLeft=10;fontSize=14;";
  const edgeStyle = "rounded=1;endArrow=block;endFill=1;strokeWidth=2;";
  const vertices = nodes.map(node => {
    const name = xmlText(node.name);
    const kind = xmlText(enumLabel("serviceTypes", node.kind));
    const label = xmlText(`<b>${name}</b><br><span style="font-size:12px">${kind}</span>`);
    return `<mxCell id="${ids.get(node.name)}" value="${label}" style="${vertexStyle}" vertex="1" parent="1"><mxGeometry x="${node.x}" y="${node.y}" width="${node.width}" height="${node.height}" as="geometry"/></mxCell>`;
  });
  const arrows = edges.map(({ from, to, points }, index) => {
    // The first and last points are terminals. draw.io attaches those to the cells.
    const waypoints = points?.slice(1, -1) ?? [];
    const route = waypoints.length
      ? `<Array as="points">${waypoints.map(({ x, y }) => `<mxPoint x="${x}" y="${y}"/>`).join("")}</Array>`
      : "";
    return `<mxCell id="edge_${index + 1}" style="${edgeStyle}" edge="1" parent="1" source="${ids.get(from)}" target="${ids.get(to)}"><mxGeometry relative="1" as="geometry">${route}</mxGeometry></mxCell>`;
  });
  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<mxfile><diagram id="dependency-graph" name="Dependency Graph"><mxGraphModel><root>',
    '<mxCell id="0"/><mxCell id="1" parent="0"/>',
    ...vertices,
    ...arrows,
    "</root></mxGraphModel></diagram></mxfile>",
    "",
  ].join("\n");
}

export function serializeMermaid({ nodes, edges }: ExportScene) {
  const ids = graphIds(nodes);
  const declarations = nodes.map(({ name }) => {
    // Mermaid decodes decimal entities in quoted labels after parsing.
    const label = name.replace(/[^a-zA-Z0-9 _.-]/gu, char =>
      char.codePointAt(0)! < 128 ? `#${char.codePointAt(0)};` : char,
    );
    return `  ${ids.get(name)}["${label}"]`;
  });
  const arrows = edges.map(({ from, to }) => `  ${ids.get(from)} --> ${ids.get(to)}`);
  return ["flowchart LR", ...declarations, ...arrows, ""].join("\n");
}

export function graphExportFileName(extension: "png" | "drawio" | "mmd") {
  const now = new Date();
  const pad = (value: number) => String(value).padStart(2, "0");
  return `dependency-graph-${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}.${extension}`;
}
