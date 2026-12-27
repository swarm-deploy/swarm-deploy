<script setup lang="ts">
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent } from "echarts/components";
import { init, use } from "echarts/core";
import { SVGRenderer } from "echarts/renderers";
import { ref, watch } from "vue";
import type { VolumeProfile } from "../../api/storage";
import { t } from "../../i18n";
import { formatBytes, formatDate } from "../../utils/format";

use([LineChart, GridComponent, TooltipComponent, SVGRenderer]);
const props = defineProps<{ points: VolumeProfile["timeline"] }>();
const plot = ref<HTMLElement>();
watch(plot, (element, _, cleanup) => {
  if (!element) return;
  const chart = init(element, undefined, { renderer: "svg" });
  const end = Date.now();
  chart.setOption({
    animation: false,
    grid: { top: 12, right: 12, bottom: 24, left: 8, outerBoundsMode: "same", outerBoundsContain: "axisLabel" },
    tooltip: { trigger: "axis", confine: true, valueFormatter: formatBytes },
    xAxis: {
      type: "time", min: end - 7 * 86400000, max: end,
      axisLabel: { color: "var(--muted)", hideOverlap: true, formatter: (ms: number) => formatDate(new Date(ms).toISOString(), { month: "short", day: "numeric" }) },
    },
    yAxis: { splitNumber: 4, type: "value", scale: true, minInterval: 1, axisLabel: { color: "var(--muted)", formatter: formatBytes }, splitLine: { lineStyle: { color: "var(--border-subtle)" } } },
    series: [{ name: t("storage.size"), type: "line", showSymbol: props.points.length === 1, symbolSize: 5, itemStyle: { color: "var(--accent)" },
      data: props.points.map(point => [Date.parse(point.timestamp), point.size_bytes]) }],
  });
  const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(() => chart.resize());
  observer?.observe(element);
  cleanup(() => { observer?.disconnect(); chart.dispose(); });
}, { flush: "post" });
</script>

<template>
  <div ref="plot" role="img" :aria-label="t('storage.history')" class="history" />
</template>

<style scoped>
.history { height: 190px; width: 100%; }
</style>
