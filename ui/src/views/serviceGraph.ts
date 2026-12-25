import { graphlib, layout } from "@dagrejs/dagre";
import type { GraphNode } from "../api/types";

export interface Point {
  x: number;
  y: number;
}

export interface Edge {
  from: string;
  to: string;
}

export interface Service extends GraphNode {
  incoming: string[];
}

export interface Box extends Service, Point {
  width: number;
  height: number;
  lines: string[];
}

export function buildGraph(nodes: GraphNode[]) {
  const services = new Map<string, Service>();
  for (const node of nodes) {
    const name = node.name.trim();
    if (name) services.set(name, { ...node, name, endpoints: node.endpoints ?? [], incoming: [], depends: [] });
  }

  const edges: Edge[] = [];
  for (const node of nodes) {
    const service = services.get(node.name.trim());
    if (!service) continue;
    for (const raw of node.depends ?? []) {
      const target = services.get(raw.trim());
      if (!target || target === service || service.depends.includes(target.name)) continue;
      service.depends.push(target.name);
      target.incoming.push(service.name);
      edges.push({ from: service.name, to: target.name });
    }
  }
  const sorted = [...services.values()].sort((a, b) => a.name.localeCompare(b.name));
  const degree = (s: Service) => s.depends.length + s.incoming.length;
  const initial = sorted.reduce<Service | undefined>((best, s) => !best || degree(s) > degree(best) ? s : best, undefined);
  return { services, sorted, edges, initial };
}

const padding = 24;
const nodeWidth = 240;

// Use the same line breaks for the interactive cards and the PNG.
function wrapName(name: string) {
  const lines: string[] = [];
  while (name.length > 24) {
    const prefix = name.slice(0, 24);
    const split = prefix.lastIndexOf("_") >= 8
      ? prefix.lastIndexOf("_")
      : Math.max(prefix.lastIndexOf("-"), prefix.lastIndexOf("."));
    const end = split < 8 ? 24 : split + 1;
    lines.push(name.slice(0, end));
    name = name.slice(end);
  }
  return [...lines, name];
}

function box(service: Service): Box {
  const lines = wrapName(service.name);
  return {
    ...service, x: padding, y: padding, width: nodeWidth,
    lines, height: 48 + lines.length * 18,
  };
}

function scene(nodes: Box[], edges: Edge[], routes: Map<Edge, Point[]>) {
  let width = 0;
  let height = 0;
  for (const node of nodes) {
    width = Math.max(width, node.x + node.width + padding);
    height = Math.max(height, node.y + node.height + padding);
  }
  for (const points of routes.values()) {
    for (const p of points) {
      width = Math.max(width, p.x + padding);
      height = Math.max(height, p.y + padding);
    }
  }
  return { nodes, edges, routes, width, height };
}

export type Scene = ReturnType<typeof scene>;
type Graph = ReturnType<typeof buildGraph>;

export function mapLayout(graph: Graph) {
  const dag = new graphlib.Graph().setGraph({
    rankdir: "LR", ranksep: 96, nodesep: 22, marginx: padding, marginy: padding,
    ranker: "tight-tree",
  });
  const nodes: Box[] = [];
  const isolated: Box[] = [];
  for (const service of graph.sorted) {
    const node = box(service);
    if (!node.depends.length && !node.incoming.length) {
      isolated.push(node);
      continue;
    }
    nodes.push(node);
    dag.setNode(node.name, { width: node.width, height: node.height });
  }
  for (const edge of graph.edges) dag.setEdge(edge.from, edge.to, {});
  const routes = new Map<Edge, Point[]>();
  if (nodes.length) {
    layout(dag);
    for (const node of nodes) {
      const center = dag.node(node.name);
      node.x = center.x - node.width / 2;
      node.y = center.y - node.height / 2;
    }
    for (const edge of graph.edges) routes.set(edge, dag.edge(edge.from, edge.to).points);
  }

  // Keep unconnected services searchable without stretching the first dependency layer.
  const columns = Math.min(4, Math.ceil(Math.sqrt(isolated.length)));
  let y = nodes.length ? dag.graph().height + padding : padding;
  for (let i = 0; i < isolated.length; i += columns) {
    const row = isolated.slice(i, i + columns);
    row.forEach((node, column) => {
      node.x = padding + column * (nodeWidth + 22);
      node.y = y;
      nodes.push(node);
    });
    y += Math.max(...row.map(node => node.height)) + 22;
  }
  return scene(nodes, graph.edges, routes);
}

export function focusLayout(graph: Graph, selected: Service, vertical: boolean) {
  const center = box(selected);
  // A mutual dependency appears once, but keeps both arrows.
  const outgoing = new Set(selected.depends);
  const related = (names: string[]) => names.map(name => box(graph.services.get(name)!));
  const left = related(selected.incoming.filter(name => !outgoing.has(name)));
  const right = related(selected.depends);
  const nodes = [...left, center, ...right];
  const edges = graph.edges.filter(edge => edge.from === center.name || edge.to === center.name);
  const routes = new Map<Edge, Point[]>();
  const gap = 18;

  if (vertical) {
    let y = padding;
    const byName = new Map<string, Box>();
    for (const node of nodes) {
      node.x = 46;
      node.y = y;
      byName.set(node.name, node);
      y += node.height + gap;
    }
    for (const edge of edges) {
      const a = byName.get(edge.from)!;
      const b = byName.get(edge.to)!;
      const offset = a.y < b.y ? 7 : -7;
      const start = a.y + a.height / 2 + offset;
      const end = b.y + b.height / 2 - offset;
      const lane = a.y < b.y ? 16 : 32;
      routes.set(edge, [{ x: a.x, y: start }, { x: lane, y: start }, { x: lane, y: end }, { x: b.x, y: end }]);
    }
  } else {
    const columns = [left, [center], right].filter(column => column.length);
    const heights = columns.map(column => column.reduce((h, node) => h + gap + node.height, -gap));
    const maxHeight = Math.max(...heights);
    columns.forEach((column, i) => {
      let y = padding + (maxHeight - heights[i]) / 2;
      for (const node of column) {
        node.x = padding + i * (nodeWidth + 92);
        node.y = y;
        y += node.height + gap;
      }
    });
  }
  return scene(nodes, edges, routes);
}

export function edgePath(a: Box, b: Box, points?: Point[]) {
  if (points?.length) {
    // Smooth only the corners so long edges follow the lanes reserved by the layout.
    const start = points[0];
    const second = points[1];
    const path = [`M ${start.x} ${start.y} L ${(start.x + second.x) / 2} ${(start.y + second.y) / 2}`];
    for (let i = 1; i < points.length - 1; i++) {
      const p = points[i];
      const next = points[i + 1];
      path.push(`Q ${p.x} ${p.y} ${(p.x + next.x) / 2} ${(p.y + next.y) / 2}`);
    }
    const last = points[points.length - 1];
    return path.join(" ") + ` L ${last.x} ${last.y}`;
  }
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  if (Math.abs(dx) < a.width && Math.abs(dy) > a.height / 2) {
    const x = a.x + a.width / 2;
    const end = b.x + b.width / 2;
    const y = dy > 0 ? a.y + a.height : a.y;
    const target = dy > 0 ? b.y : b.y + b.height;
    const mid = (y + target) / 2;
    return `M ${x} ${y} C ${x} ${mid}, ${end} ${mid}, ${end} ${target}`;
  }
  const x = dx > 0 ? a.x + a.width : a.x;
  const end = dx > 0 ? b.x : b.x + b.width;
  const mid = (x + end) / 2;
  const offset = b.depends.includes(a.name) ? Math.sign(dx) * 9 : 0;
  const y = a.y + a.height / 2 + offset;
  const target = b.y + b.height / 2 + offset;
  return `M ${x} ${y} C ${mid} ${y}, ${mid} ${target}, ${end} ${target}`;
}
