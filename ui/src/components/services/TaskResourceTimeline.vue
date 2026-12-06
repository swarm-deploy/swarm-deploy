<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";

import { ApiError } from "../../api/client";
import { fetchClusterInfo } from "../../api/cluster";
import {
  fetchTaskResourceTimeline,
  type ContainerTimeline,
  type ResourceWindow,
  type TimelinePoint,
} from "../../api/resourceProfiles";
import { formatNumber, locale, t } from "../../i18n";
import { formatNanoCPU } from "../../utils/format";

const props = defineProps<{ taskId: string }>();

const chartWidth = 600;
const chartHeight = 132;
const plotLeft = 54;
const plotRight = 592;
const plotTop = 8;
const plotBottom = 122;

const journalEnabled = ref(false);
const journalChecked = ref(false);
const window = ref<ResourceWindow>("1h");
const timeline = ref<ContainerTimeline | null>(null);
const loading = ref(false);
const failed = ref(false);
const missing = ref(false);

interface ChartDefinition {
  key: "cpu" | "ram";
  title: string;
  average: number[];
  maximum: number[];
  scaleMax: number;
}

onMounted(async () => {
  try {
    const info = await fetchClusterInfo();
    journalEnabled.value = info.journal_enabled === true;
  } catch {
    journalEnabled.value = false;
  } finally {
    journalChecked.value = true;
  }
});

watch([() => props.taskId, window, journalEnabled, journalChecked], async ([taskId, selectedWindow, enabled, checked], _, onCleanup) => {
  let current = true;
  onCleanup(() => { current = false; });
  timeline.value = null;
  failed.value = false;
  missing.value = false;
  if (!checked || !enabled || !taskId) {
    loading.value = false;
    return;
  }

  loading.value = true;
  try {
    const result = await fetchTaskResourceTimeline(taskId, selectedWindow);
    if (!current) return;
    timeline.value = result;
    missing.value = result.points.length === 0;
  } catch (reason) {
    if (!current) return;
    missing.value = reason instanceof ApiError && reason.status === 404;
    failed.value = !missing.value;
  } finally {
    if (current) loading.value = false;
  }
}, { immediate: true });

const points = computed(() => timeline.value?.points ?? []);
const charts = computed<ChartDefinition[]>(() => [
  createChart("cpu", "CPU", points.value.map((point) => point.cpu_avg), points.value.map((point) => point.cpu_max)),
  createChart("ram", "RAM", points.value.map((point) => point.mem_avg_mb), points.value.map((point) => point.mem_max_mb)),
]);

function createChart(key: ChartDefinition["key"], title: string, average: number[], maximum: number[]): ChartDefinition {
  return { key, title, average, maximum, scaleMax: Math.max(0, ...maximum, ...average) };
}

function x(index: number, count: number): number {
  if (count < 2) return (plotLeft + plotRight) / 2;
  return plotLeft + index / (count - 1) * (plotRight - plotLeft);
}

function y(value: number, scaleMax: number): number {
  if (scaleMax <= 0) return plotBottom;
  return plotBottom - value / scaleMax * (plotBottom - plotTop);
}

function line(values: number[], scaleMax: number): string {
  return values.map((value, index) => `${x(index, values.length)},${y(value, scaleMax)}`).join(" ");
}

function metric(value: number, chart: ChartDefinition): string {
  if (chart.key === "cpu") return formatNanoCPU(value * 1e9);
  return `${formatNumber(value, { maximumFractionDigits: 1 })} MiB`;
}

function timestamp(value: string): string {
  return new Intl.DateTimeFormat(locale(), {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }).format(new Date(value));
}

function tooltip(point: TimelinePoint, chart: ChartDefinition): string {
  const average = chart.key === "cpu" ? point.cpu_avg : point.mem_avg_mb;
  const maximum = chart.key === "cpu" ? point.cpu_max : point.mem_max_mb;
  return `${timestamp(point.bucket_ts)} · ${t('resourceProfiles.average')}: ${metric(average, chart)} · ${t('resourceProfiles.peak')}: ${metric(maximum, chart)}`;
}
</script>

<template>
  <section v-if="journalEnabled" class="task-resource-timeline" aria-labelledby="task-resource-timeline-title">
    <header class="task-resource-timeline-header">
      <h4 id="task-resource-timeline-title">{{ t('resourceProfiles.taskTimeline') }}</h4>
      <label>
        <span>{{ t('resourceProfiles.window') }}</span>
        <select v-model="window" :aria-label="t('resourceProfiles.window')">
          <option value="1h">1h</option>
          <option value="24h">24h</option>
          <option value="7d">7d</option>
        </select>
      </label>
    </header>

    <p v-if="loading" class="task-resource-status" role="status">{{ t('common.loading') }}</p>
    <p v-else-if="failed" class="task-resource-status task-resource-error" role="alert">{{ t('resourceProfiles.unavailable') }}</p>
    <p v-else-if="missing" class="task-resource-status">{{ t('resourceProfiles.noData') }}</p>

    <div v-else-if="points.length" class="task-resource-charts">
      <article v-for="chart in charts" :key="chart.key" class="task-resource-chart" :class="`task-resource-chart--${chart.key}`">
        <header class="task-resource-chart-header">
          <h5>{{ chart.title }}</h5>
          <div class="task-resource-chart-values">
            <span>{{ t('resourceProfiles.average') }} <strong>{{ metric(chart.average.at(-1) ?? 0, chart) }}</strong></span>
            <span>{{ t('resourceProfiles.peak') }} <strong>{{ metric(Math.max(0, ...chart.maximum), chart) }}</strong></span>
          </div>
        </header>

        <svg
          class="task-resource-chart-plot"
          :viewBox="`0 0 ${chartWidth} ${chartHeight}`"
          role="img"
          :aria-label="t('resourceProfiles.chartLabel', { metric: chart.title })"
        >
          <line v-for="position in [plotTop, (plotTop + plotBottom) / 2, plotBottom]" :key="position" :x1="plotLeft" :x2="plotRight" :y1="position" :y2="position" />
          <text x="48" :y="plotTop + 4">{{ metric(chart.scaleMax, chart) }}</text>
          <text x="48" :y="(plotTop + plotBottom) / 2 + 4">{{ metric(chart.scaleMax / 2, chart) }}</text>
          <text x="48" :y="plotBottom + 4">{{ metric(0, chart) }}</text>
          <polyline class="task-resource-line task-resource-line--maximum" :points="line(chart.maximum, chart.scaleMax)" />
          <polyline class="task-resource-line task-resource-line--average" :points="line(chart.average, chart.scaleMax)" />
          <g v-for="(point, index) in points" :key="point.bucket_ts">
            <circle
              class="task-resource-point"
              :cx="x(index, points.length)"
              :cy="y(chart.average[index], chart.scaleMax)"
              r="7"
            >
              <title>{{ tooltip(point, chart) }}</title>
            </circle>
          </g>
        </svg>

        <footer class="task-resource-chart-range">
          <time :datetime="points[0].bucket_ts">{{ timestamp(points[0].bucket_ts) }}</time>
          <span class="task-resource-chart-legend" :aria-label="t('resourceProfiles.legend')">
            <span class="task-resource-legend-average">{{ t('resourceProfiles.average') }}</span>
            <span class="task-resource-legend-maximum">{{ t('resourceProfiles.peak') }}</span>
          </span>
          <time :datetime="points.at(-1)?.bucket_ts">{{ timestamp(points.at(-1)?.bucket_ts ?? '') }}</time>
        </footer>
      </article>
    </div>
  </section>
</template>

<style scoped>
.task-resource-timeline { min-width: 0; display: grid; gap: 12px; padding: 14px; border-bottom: 1px solid var(--border-subtle); }
.task-resource-timeline-header { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.task-resource-timeline-header h4 { margin: 0; font-size: .84rem; }
.task-resource-timeline-header label { display: flex; align-items: center; gap: 7px; color: var(--muted); font-size: .7rem; }
.task-resource-timeline-header select { min-height: 28px; border: 1px solid var(--border-default); border-radius: 6px; background: var(--surface-input); color: var(--text); padding: 3px 7px; font: inherit; }
.task-resource-charts { display: grid; gap: 16px; }
.task-resource-chart { min-width: 0; display: grid; gap: 7px; }
.task-resource-chart-header { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; }
.task-resource-chart-header h5 { margin: 0; font-size: .78rem; }
.task-resource-chart-values { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 5px 12px; color: var(--muted); font-size: .66rem; font-variant-numeric: tabular-nums; }
.task-resource-chart-values strong { color: var(--text); font-weight: 600; }
.task-resource-chart-plot { display: block; width: 100%; height: auto; overflow: visible; }
.task-resource-chart-plot line { stroke: var(--border-subtle); stroke-width: 1; vector-effect: non-scaling-stroke; }
.task-resource-chart-plot text { fill: var(--muted); font-size: 9px; text-anchor: end; }
.task-resource-line { fill: none; stroke-linecap: round; stroke-linejoin: round; stroke-width: 1.6; vector-effect: non-scaling-stroke; }
.task-resource-line--average { stroke: var(--accent); stroke-width: 2; }
.task-resource-line--maximum { stroke: var(--warning); stroke-dasharray: 4 3; }
.task-resource-point { fill: transparent; stroke: transparent; }
.task-resource-chart-range { display: grid; grid-template-columns: 1fr auto 1fr; align-items: center; gap: 8px; color: var(--muted); font-size: .62rem; font-variant-numeric: tabular-nums; }
.task-resource-chart-range time:last-child { text-align: right; }
.task-resource-chart-legend { display: flex; gap: 10px; }
.task-resource-chart-legend span { display: inline-flex; align-items: center; gap: 4px; }
.task-resource-chart-legend span::before { width: 13px; border-top: 2px solid var(--accent); content: ""; }
.task-resource-chart-legend .task-resource-legend-maximum::before { border-color: var(--warning); border-top-style: dashed; }
.task-resource-status { margin: 0; color: var(--muted); font-size: .75rem; }
.task-resource-error { color: var(--error); }

@media (max-width: 520px) {
  .task-resource-chart-header { align-items: flex-start; flex-direction: column; }
  .task-resource-chart-values { justify-content: flex-start; }
  .task-resource-chart-range { grid-template-columns: 1fr 1fr; }
  .task-resource-chart-legend { grid-column: 1 / -1; grid-row: 1; }
}
</style>
