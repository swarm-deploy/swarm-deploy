<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { enumLabel, t } from "../i18n";
import AppButton from "../components/common/AppButton.vue";
import { edgePath, type Box, type Scene, type Point, type Service } from "./serviceGraph";
import { downloadGraph } from "./graphImage";

const props = defineProps<{
  scene: Scene;
  focus: boolean;
  selected: Service;
  moved: Map<string, Point>;
}>();
const emit = defineEmits<{
  select: [name: string];
  narrow: [value: boolean];
  move: [name: string, point: Point];
}>();

const nodes = computed(() => props.scene.nodes.map(node =>
  props.focus ? node : { ...node, ...props.moved.get(node.name) },
));
const byName = computed(() => new Map(nodes.value.map(node => [node.name, node])));
const edges = computed(() => props.scene.edges.map(edge => {
  const { from, to } = edge;
  const manual = !props.focus && (props.moved.has(from) || props.moved.has(to));
  const path = edgePath(byName.value.get(from)!, byName.value.get(to)!, manual ? undefined : props.scene.routes.get(edge));
  return { ...edge, path };
}));

const hovered = ref("");
const inspected = ref<{ from: string; to: string }>();
const highlighted = computed(() =>
  (!props.focus && byName.value.get(hovered.value)) || props.selected,
);
function relation(node: Box) {
  if (node.name === highlighted.value.name) return "selected";
  if (highlighted.value.depends.includes(node.name)) return "outgoing";
  if (highlighted.value.incoming.includes(node.name)) return "incoming";
  return "unrelated";
}
function direction(from: string, to: string) {
  if (from === highlighted.value.name) return "outgoing";
  if (to === highlighted.value.name) return "incoming";
  return "other";
}

const viewport = ref<HTMLElement>();
const width = ref(0);
const height = ref(0);
const zoom = ref(1);
const offset = ref({ x: 0, y: 0 });
const clamp = (n: number, min: number, max: number) => Math.min(max, Math.max(min, n));

function pan(x: number, y: number) {
  const w = props.scene.width * zoom.value;
  const h = props.scene.height * zoom.value;
  offset.value = {
    x: w <= width.value ? (width.value - w) / 2 : clamp(x, width.value - w, 0),
    y: h <= height.value ? (height.value - h) / 2 : clamp(y, height.value - h, 0),
  };
}

function center(name = props.selected.name) {
  const node = byName.value.get(name);
  if (!node) return;
  pan(width.value / 2 - (node.x + node.width / 2) * zoom.value,
    height.value / 2 - (node.y + node.height / 2) * zoom.value);
}

function reset(fit = false) {
  hovered.value = "";
  inspected.value = undefined;
  const { width: w, height: h } = props.scene;
  const scale = Math.min(width.value / w, height.value / h, 1);
  const minZoom = props.focus && width.value >= 680 ? .7 : .85;
  zoom.value = fit ? scale : Math.max(minZoom, scale);
  center();
}

function scaleTo(scale: number, x = width.value / 2, y = height.value / 2) {
  const min = Math.min(.25, width.value / props.scene.width, height.value / props.scene.height);
  const next = clamp(scale, min, 2.5);
  const ratio = next / zoom.value;
  zoom.value = next;
  pan(x - (x - offset.value.x) * ratio, y - (y - offset.value.y) * ratio);
}

function wheel(event: WheelEvent) {
  const bounds = viewport.value!.getBoundingClientRect();
  scaleTo(zoom.value * (event.deltaY < 0 ? 1.12 : 1 / 1.12), event.clientX - bounds.left, event.clientY - bounds.top);
}

function onResize() {
  const el = viewport.value!;
  width.value = el.clientWidth;
  height.value = el.clientHeight;
  emit("narrow", width.value < 680);
  reset();
}

let observer: ResizeObserver | undefined;
onMounted(() => {
  onResize();
  if (typeof ResizeObserver !== "undefined") {
    observer = new ResizeObserver(onResize);
    observer.observe(viewport.value!);
  }
});
onBeforeUnmount(() => observer?.disconnect());
watch(() => props.scene, () => {
  exportError.value = "";
  reset();
});
watch(() => props.selected.name, () => {
  hovered.value = "";
  inspected.value = undefined;
  center();
});

const pointers = new Map<number, Point>();
let drag: { start: Point; origin: Point; node?: Box } | undefined;
let dragging = false;

function pointerDown(event: PointerEvent) {
  if (event.button !== 0) return;
  inspected.value = undefined;
  const target = (event.target as Element).closest<HTMLElement | SVGPathElement>(".graph-node, .edge-hit") ?? viewport.value!;
  target.setPointerCapture(event.pointerId);
  const start = { x: event.clientX, y: event.clientY };
  pointers.set(event.pointerId, start);
  if (pointers.size > 1) {
    drag = undefined;
    dragging = true;
    return;
  }
  dragging = false;
  const node = !props.focus && event.pointerType !== "touch"
    ? byName.value.get(target.dataset.name ?? "")
    : undefined;
  drag = { start, origin: node ?? offset.value, node };
}

function pointerMove(event: PointerEvent) {
  if (!pointers.has(event.pointerId)) return;
  const previous = pointers.get(event.pointerId)!;
  const point = { x: event.clientX, y: event.clientY };
  pointers.set(event.pointerId, point);
  if (pointers.size === 2) {
    const other = [...pointers.values()].find(p => p !== point)!;
    const distance = (p: Point) => Math.max(1, Math.hypot(p.x - other.x, p.y - other.y));
    const rect = viewport.value!.getBoundingClientRect();
    scaleTo(zoom.value * distance(point) / distance(previous),
      (point.x + other.x) / 2 - rect.left, (point.y + other.y) / 2 - rect.top);
    return;
  }
  if (!drag) return;
  const { start, origin, node } = drag;
  const dx = point.x - start.x;
  const dy = point.y - start.y;
  if (!dragging && Math.hypot(dx, dy) < 5) return;
  dragging = true;
  hovered.value = "";
  if (node) {
    emit("move", node.name, {
      x: clamp(origin.x + dx / zoom.value, 8, props.scene.width - node.width - 8),
      y: clamp(origin.y + dy / zoom.value, 8, props.scene.height - node.height - 8),
    });
  } else {
    pan(origin.x + dx, origin.y + dy);
  }
}

function endPointer(event: PointerEvent) {
  pointers.delete(event.pointerId);
  drag = undefined;
}

function jump(event: MouseEvent) {
  const rect = (event.currentTarget as Element).querySelector("svg")!.getBoundingClientRect();
  pan(width.value / 2 - (event.clientX - rect.left) / rect.width * props.scene.width * zoom.value,
    height.value / 2 - (event.clientY - rect.top) / rect.height * props.scene.height * zoom.value);
}

const exporting = ref(false);
const exportError = ref("");
async function download() {
  exporting.value = true;
  exportError.value = "";
  try {
    await downloadGraph(nodes.value, edges.value, props.scene.width, props.scene.height);
  } catch (error) {
    exportError.value = error instanceof Error ? error.message : t("graph.exportFailed");
  } finally {
    exporting.value = false;
  }
}
defineExpose({ center, reset, exporting, download });
</script>

<template>
  <div class="graph-frame">
    <div
      ref="viewport"
      class="graph-viewport"
      @wheel.prevent="wheel"
      @pointerdown="pointerDown"
      @pointermove="pointerMove"
      @pointerup="endPointer"
      @pointercancel="endPointer"
      @lostpointercapture="endPointer"
    >
      <div
        class="graph-stage"
        :style="{ width: scene.width + 'px', height: scene.height + 'px',
          transform: 'translate(' + offset.x + 'px,' + offset.y + 'px) scale(' + zoom + ')' }"
      >
        <svg :width="scene.width" :height="scene.height" aria-hidden="true">
          <defs>
            <marker
              v-for="color in ['incoming', 'outgoing', 'other']" :id="'arrow-' + color" :key="color"
              markerWidth="8" markerHeight="8" refX="8" refY="4" orient="auto" markerUnits="userSpaceOnUse"
            >
              <path d="M0 0 L8 4 L0 8Z" :class="color" fill="currentColor" />
            </marker>
          </defs>
          <g v-for="edge in edges" :key="edge.from + '>' + edge.to" fill="none">
            <path
              :d="edge.path"
              :class="direction(edge.from, edge.to)"
              stroke="currentColor" stroke-width="2"
              :marker-end="'url(#arrow-' + direction(edge.from, edge.to) + ')'"
            />
            <path
              class="edge-hit" :d="edge.path" stroke="transparent" stroke-width="14"
              @click="!dragging && (inspected = edge)"
            >
              <title>{{ edge.from }} → {{ edge.to }}</title>
            </path>
          </g>
        </svg>
        <button
          v-for="node in nodes"
          :key="node.name"
          type="button"
          class="graph-node"
          :class="relation(node)"
          :data-name="node.name"
          :aria-pressed="node.name === selected.name"
          :aria-label="node.name + ' · ' + enumLabel('serviceTypes', node.kind)"
          :style="{ left: node.x + 'px', top: node.y + 'px', width: node.width + 'px', height: node.height + 'px' }"
          @click="(!dragging || !$event.detail) && emit('select', node.name)"
          @pointermove="hovered = $event.pointerType === 'mouse' && !$event.buttons ? node.name : ''"
          @pointerleave="hovered = ''"
          @focus="($event.target as HTMLElement).matches(':focus-visible') && center(node.name)"
        >
          <strong><span v-for="(line, i) in node.lines" :key="i">{{ line }}</span></strong>
          <small>{{ enumLabel('serviceTypes', node.kind) }}</small>
        </button>
      </div>
    </div>
    <div v-if="inspected" class="edge-info">
      <button type="button" @click="emit('select', inspected.from); inspected = undefined">{{ inspected.from }}</button>
      <span>→</span>
      <button type="button" @click="emit('select', inspected.to); inspected = undefined">{{ inspected.to }}</button>
      <AppButton compact variant="secondary" :aria-label="t('common.close')" @click="inspected = undefined">×</AppButton>
    </div>
    <div class="zoom">
      <AppButton compact variant="secondary" :aria-label="t('graph.zoomOut')" @click="scaleTo(zoom / 1.25)">−</AppButton>
      <AppButton compact variant="secondary" :aria-label="t('graph.actualSize')" @click="scaleTo(1)">{{ Math.round(zoom * 100) }}%</AppButton>
      <AppButton compact variant="secondary" :aria-label="t('graph.zoomIn')" @click="scaleTo(zoom * 1.25)">+</AppButton>
      <AppButton compact variant="secondary" @click="reset(true)">{{ t('graph.fit') }}</AppButton>
    </div>
    <button
      v-if="!focus && width > 630 && (scene.width * zoom > width || scene.height * zoom > height)"
      class="minimap" type="button" :aria-label="t('graph.minimap')" @click="$event.detail ? jump($event) : reset(true)"
    >
      <svg :viewBox="'0 0 ' + scene.width + ' ' + scene.height" preserveAspectRatio="none" aria-hidden="true">
        <rect
          v-for="node in nodes" :key="node.name" :x="node.x" :y="node.y" :width="node.width" :height="node.height"
          :fill="node.name === selected.name ? 'var(--accent)' : 'var(--muted)'"
        />
        <rect
          :x="-offset.x / zoom" :y="-offset.y / zoom" :width="width / zoom" :height="height / zoom"
          fill="var(--accent-muted)" stroke="var(--accent)" stroke-width="2" vector-effect="non-scaling-stroke"
        />
      </svg>
    </button>
    <p v-if="exportError" role="alert" class="meta">{{ t('graph.exportError', { error: exportError }) }}</p>
  </div>
</template>

<style scoped>
.graph-frame {
  position: relative;
  min-width: 0;
  height: var(--canvas-height);
  border: 1px solid var(--line);
  border-radius: 10px;
  overflow: hidden;
  background: radial-gradient(var(--graph-grid) 1px, transparent 1px) 0 0 / 18px 18px, var(--graph-stage);
}
.graph-viewport { position: absolute; inset: 0 0 52px; overflow: clip; cursor: grab; touch-action: none; user-select: none; }
.graph-viewport:active { cursor: grabbing; }
.graph-stage { position: absolute; transform-origin: top left; }
.graph-node {
  position: absolute;
  font: inherit;
  text-align: left;
  border: 1px solid var(--border-strong);
  padding: 8px 12px;
  color: var(--text);
  background: var(--graph-node);
}
.edge-hit { cursor: pointer; }
g:hover path:first-child { opacity: 1; stroke-width: 3; }
.edge-info {
  position: absolute;
  top: 8px;
  left: 8px;
  right: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 6px;
  border-radius: 8px;
  border: 1px solid var(--line);
  background: var(--card);
}
.edge-info > button:not(.app-button) {
  padding: 6px;
  border: 0;
  background: transparent;
  color: var(--accent-strong);
  overflow-wrap: anywhere;
}
.graph-node strong span { display: block; }
.graph-node strong { display: block; font: 600 14px/18px monospace; word-break: break-all; }
.graph-node small { display: block; color: var(--muted); font-size: .76rem; margin-top: 4px; }
.graph-node:hover, .minimap:hover { transform: none; filter: none; }
.graph-node:focus-visible, .minimap:focus-visible { outline: 3px solid var(--accent-focus); outline-offset: 2px; }
.graph-node.unrelated { opacity: .63; }
.graph-node.incoming { border-color: var(--incoming); }
.graph-node.outgoing { border-color: var(--outgoing); }
.graph-node.selected { background: var(--control-primary); border-color: var(--accent-border); color: var(--text-on-accent); }
.graph-node.selected small { color: inherit; }
path.incoming { color: var(--incoming); }
path.outgoing { color: var(--outgoing); }
path.other { color: var(--muted); opacity: .45; }
.zoom { position: absolute; left: 10px; bottom: 9px; display: flex; gap: 4px; }
.zoom :deep(button) { font-size: .83rem; padding: 8px 11px; }
.minimap { position: absolute; right: 10px; bottom: 9px; padding: 5px; background: var(--card); border: 1px solid var(--line); }
.minimap svg { width: 96px; height: 110px; display: block; }
[role="alert"] { position: absolute; top: 0; padding: 8px; background: var(--card); }
</style>
