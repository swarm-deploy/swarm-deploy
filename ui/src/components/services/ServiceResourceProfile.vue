<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { fetchClusterInfo } from "../../api/cluster";
import { fetchServiceResourceProfile, type ResourceProfile, type ResourceWindow } from "../../api/resourceProfiles";
import { formatNumber, t } from "../../i18n";
import { openNewAssistantChat } from "../../router/assistant";
import { useAssistantStore } from "../../stores/assistant";
import { formatNanoCPU } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppPanel from "../common/AppPanel.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";

const props = defineProps<{ service: string }>();
const router = useRouter();
const assistant = useAssistantStore();
const enabled = ref(false);
const window = ref<ResourceWindow>("24h");
const profile = ref<ResourceProfile | null>(null);
const hasDisplayedData = ref(false);
const loading = ref(false);
const failed = ref(false);

function hasData(value: ResourceProfile) {
  // Long windows can contain hourly aggregates after five-minute detail has expired.
  return value.observed_containers > 0 || value.active_tasks_max > 0 ||
    !!value.container_detail_from || value.usage.cpu_max > 0 || value.usage.mem_max_mb > 0 ||
    value.signals.oom_kills_total > 0;
}

watch(() => props.service, () => {
  hasDisplayedData.value = false;
  profile.value = null;
}, { flush: "sync" });

watch(() => props.service, async (_, __, onCleanup) => {
  let current = true;
  onCleanup(() => { current = false; });
  enabled.value = false;
  try {
    const info = await fetchClusterInfo();
    if (current) enabled.value = info.journal_enabled;
  } catch {
    // Optional integration: older servers or disabled/unavailable journal must not affect service details.
  }
}, { immediate: true });

watch([() => props.service, enabled, window], async ([service, available, selectedWindow], _, onCleanup) => {
  let current = true;
  onCleanup(() => { current = false; });
  profile.value = null;
  failed.value = false;
  if (!available || !service) {
    loading.value = false;
    return;
  }
  loading.value = true;
  try {
    const data = await fetchServiceResourceProfile(service, selectedWindow);
    if (current && hasData(data)) {
      profile.value = data;
      hasDisplayedData.value = true;
    }
  } catch {
    if (current) failed.value = true;
  } finally {
    if (current) loading.value = false;
  }
}, { immediate: true });

const metrics = computed(() => {
  const data = profile.value;
  if (!data) return [];
  return [
    { label: "CPU p95", value: data.usage.cpu_p95, limit: data.configured.cpu_limit, unit: "cpu" },
    { label: "RAM p95", value: data.usage.mem_p95_mb, limit: data.configured.mem_limit_mb, unit: "MiB" },
    { label: "RAM max", value: data.usage.mem_max_mb, limit: data.configured.mem_limit_mb, unit: "MiB" },
  ];
});

function formatMetric(value: number, unit: string) {
  if (unit === "cpu") return formatNanoCPU(value * 1e9);
  return `${formatNumber(value, { maximumFractionDigits: 2 })} ${unit}`;
}

async function analyze() {
  if (!assistant.enabled || assistant.pending || !profile.value) return;
  const prompt = t("resourceProfiles.analyzePrompt", { service: props.service, window: window.value });
  if (await openNewAssistantChat(router)) assistant.prefilledPrompt = prompt;
}
</script>

<template>
  <AppPanel
    v-if="enabled && hasDisplayedData"
    tag="section" class="service-section resource-profile" header-class="resource-profile-header"
    :aria-label="t('resourceProfiles.title')"
  >
    <template #header>
      <h3>{{ t('resourceProfiles.title') }}</h3>
      <label class="resource-window">
        <span>{{ t('resourceProfiles.window') }}</span>
        <select v-model="window" :aria-label="t('resourceProfiles.window')">
          <option value="1h">1h</option>
          <option value="24h">24h</option>
          <option value="7d">7d</option>
        </select>
      </label>
    </template>
    <p v-if="loading" class="meta" role="status">{{ t('common.loading') }}</p>
    <p v-else-if="!profile" class="meta" role="status">
      {{ t(failed ? 'resourceProfiles.unavailable' : 'resourceProfiles.noData') }}
    </p>
    <template v-else>
      <div class="resource-metrics">
        <div v-for="metric in metrics" :key="metric.label">
          <div class="resource-metric-label">
            <strong>{{ metric.label }}</strong>
            <span>{{ formatMetric(metric.value, metric.unit) }} / {{ metric.limit > 0 ? formatMetric(metric.limit, metric.unit) : t('resourceProfiles.unlimited') }}</span>
          </div>
          <progress
            v-if="metric.limit > 0"
            :aria-label="metric.label" :aria-valuetext="formatMetric(metric.value, metric.unit)"
            :class="{ 'resource-over-limit': metric.value >= metric.limit }"
            :value="Math.min(metric.value, metric.limit)" :max="metric.limit"
          />
        </div>
      </div>
      <div class="resource-signals">
        <AppStatusBadge v-if="profile.usage.cpu_throttled_ratio > 0.15" variant="warning" filled>{{ t('resourceProfiles.throttled') }}</AppStatusBadge>
        <AppStatusBadge v-if="profile.signals.oom_kills_total > 0" variant="error" filled>OOM ({{ profile.signals.oom_kills_total }})</AppStatusBadge>
        <AppStatusBadge v-if="profile.signals.mem_trend === 'MONOTONIC_GROWTH' || profile.signals.leaking_containers.length > 0" variant="error" filled>{{ t('resourceProfiles.memoryLeak') }}</AppStatusBadge>
        <AppStatusBadge v-if="profile.signals.mem_skew_ratio > 2 || profile.signals.cpu_skew_ratio > 2" variant="warning" filled>{{ t('resourceProfiles.replicaSkew') }}</AppStatusBadge>
      </div>
      <AppButton v-if="assistant.enabled" variant="secondary" compact :disabled="assistant.pending" @click="analyze">{{ t('resourceProfiles.analyze') }}</AppButton>
    </template>
  </AppPanel>
</template>

<style scoped>
.resource-profile :deep(.resource-profile-header) {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}
.resource-profile h3 { margin: 0; font-size: 1rem; }
.resource-window, .resource-metric-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}
.resource-window { font-size: 12px; justify-content: flex-start; }
.resource-window select { padding: 4px 8px; }
.resource-metrics { display: grid; gap: 12px; }
.resource-metric-label { font-size: 13px; margin-bottom: 5px; }
.resource-metric-label span { color: var(--muted); font-variant-numeric: tabular-nums; }
.resource-metrics progress { display: block; width: 100%; height: 8px; accent-color: var(--accent); }
.resource-metrics .resource-over-limit { accent-color: var(--error); }
.resource-signals { display: flex; flex-wrap: wrap; gap: 6px; margin: 12px 0; }
</style>
