<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { ApiError } from "../../api/client";
import type { ServiceSpecResponse } from "../../api/types";
import { fetchClusterInfo } from "../../api/cluster";
import { fetchServiceResourceProfile, type ResourceProfile, type ResourceWindow } from "../../api/resourceProfiles";
import { resolveAssistantContext } from "../../composables/useAssistantContext";
import { formatNumber, t } from "../../i18n";
import { openNewAssistantChat } from "../../router/assistant";
import { useAssistantStore } from "../../stores/assistant";
import AppButton from "../common/AppButton.vue";
import AppPanel from "../common/AppPanel.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppSelect from "../common/AppSelect.vue";
import AppTable from "../common/AppTable.vue";

const props = defineProps<{
  service: string;
  spec?: Pick<ServiceSpecResponse, "requested_ram_bytes" | "limit_ram_bytes" | "requested_cpu_nano" | "limit_cpu_nano">;
}>();
const router = useRouter();
const assistant = useAssistantStore();
const serviceReference = computed(() => resolveAssistantContext(router.currentRoute.value));
const enabled = ref(false);
const window = ref<ResourceWindow>("24h");
const profile = ref<ResourceProfile | null>(null);
const profileConfigured = ref<ResourceProfile["configured"] | null>(null);
const windowOptions: { value: ResourceWindow; label: string }[] = [
  { value: "1h", label: "1h" },
  { value: "24h", label: "24h" },
  { value: "7d", label: "7d" },
];
const loading = ref(false);
const failed = ref(false);

function hasData(value: ResourceProfile) {
  // Long windows can contain hourly aggregates after five-minute detail has expired.
  return value.observed_containers > 0 || value.active_tasks_max > 0 ||
    !!value.container_detail_from || value.usage.cpu_max > 0 || value.usage.mem_max_mb > 0 ||
    value.signals.oom_kills_total > 0;
}

watch(() => props.service, () => {
  profileConfigured.value = null;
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
    if (current) {
      profileConfigured.value = data.configured;
      if (hasData(data)) profile.value = data;
    }
  } catch (reason) {
    if (current) failed.value = !(reason instanceof ApiError && reason.status === 404);
  } finally {
    if (current) loading.value = false;
  }
}, { immediate: true });

const configured = computed(() => profileConfigured.value ?? (props.spec ? {
  cpu_reservation: (props.spec.requested_cpu_nano ?? 0) / 1e9,
  cpu_limit: (props.spec.limit_cpu_nano ?? 0) / 1e9,
  mem_reservation_mb: (props.spec.requested_ram_bytes ?? 0) / (1024 * 1024),
  mem_limit_mb: (props.spec.limit_ram_bytes ?? 0) / (1024 * 1024),
} : null));

const resources = computed(() => [
  {
    key: "cpu",
    label: t("resourceProfiles.cpu"),
    reservation: configured.value?.cpu_reservation,
    limit: configured.value?.cpu_limit,
    average: profile.value?.usage.cpu_avg,
    p95: profile.value?.usage.cpu_p95,
    maximum: profile.value?.usage.cpu_max,
  },
  {
    key: "ram",
    label: t("resourceProfiles.ram"),
    reservation: configured.value?.mem_reservation_mb,
    limit: configured.value?.mem_limit_mb,
    average: profile.value?.usage.mem_avg_mb,
    p95: profile.value?.usage.mem_p95_mb,
    maximum: profile.value?.usage.mem_max_mb,
  },
] as const);

function formatMetric(value: number | undefined, key: "cpu" | "ram") {
  if (value === undefined) return t("common.notApplicable");
  const precision = key === "cpu" ? 3 : 2;
  const min = 10 ** -precision;
  const amount = value > 0 && value < min
    ? t("resourceProfiles.belowPrecision", { amount: formatNumber(min) })
    : formatNumber(value, { maximumFractionDigits: precision });
  return t(key === "cpu" ? "common.cpuAmount" : "resourceProfiles.memoryAmount", { amount });
}

function formatLimit(value: number | undefined, key: "cpu" | "ram") {
  return value === 0 ? t("resourceProfiles.unlimited") : formatMetric(value, key);
}

function usageClass(value: number, limit: number) {
  if (value >= limit) return "resource-over-limit";
  return value / limit >= 0.8 ? "resource-near-limit" : "";
}

async function analyze() {
  const reference = serviceReference.value;
  if (!assistant.enabled || assistant.pending || !profile.value || reference?.type !== "service") return;
  const text = t("resourceProfiles.analyzePrompt", { window: window.value });
  if (await openNewAssistantChat(router, "prepared")) {
    assistant.prefilledPrompt = { text, context: [reference] };
  }
}
</script>

<template>
  <AppPanel
    v-if="spec || enabled"
    tag="section" class="service-section detail-section resource-profile" header-class="resource-profile-header"
    aria-labelledby="service-resources-title"
  >
    <template #header>
      <div>
        <h3 id="service-resources-title">{{ t('common.resources') }}</h3>
        <span class="meta resource-per-replica">{{ t('resourceProfiles.perReplica') }}</span>
      </div>
      <div v-if="enabled" class="resource-window">
        <span>{{ t('resourceProfiles.window') }}</span>
        <AppSelect v-model="window" :options="windowOptions" :label="t('resourceProfiles.window')" />
      </div>
    </template>
    <AppTable summary fixed :aria-label="t('service.resources')">
      <template #colgroup>
        <colgroup><col class="resource-label-column" /><col /><col /></colgroup>
      </template>
      <template #head>
        <tr>
          <th scope="col"></th>
          <th v-for="resource in resources" :key="resource.key" scope="col">{{ resource.label }}</th>
        </tr>
      </template>
      <tr>
        <th scope="row">{{ t('resourceProfiles.reservation') }}</th>
        <td v-for="resource in resources" :key="resource.key">{{ formatMetric(resource.reservation, resource.key) }}</td>
      </tr>
      <tr>
        <th scope="row">{{ t('resourceProfiles.limit') }}</th>
        <td v-for="resource in resources" :key="resource.key">{{ formatLimit(resource.limit, resource.key) }}</td>
      </tr>
      <template v-if="profile">
        <tr>
          <th scope="row">{{ t('resourceProfiles.average') }}</th>
          <td v-for="resource in resources" :key="resource.key">{{ formatMetric(resource.average, resource.key) }}</td>
        </tr>
        <tr>
          <th scope="row">{{ t('resourceProfiles.p95') }}</th>
          <td v-for="resource in resources" :key="resource.key">
            <div class="resource-metric-label">
              <span>{{ formatMetric(resource.p95, resource.key) }}</span>
              <span v-if="resource.limit && resource.p95 !== undefined" class="meta" :title="t('resourceProfiles.limitComparison')">
                {{ formatNumber(resource.p95 / resource.limit, { style: 'percent', maximumFractionDigits: 0 }) }}
              </span>
            </div>
            <progress
              v-if="resource.limit && resource.p95 !== undefined"
              :aria-label="t('resourceProfiles.p95Metric', { metric: resource.label })"
              :aria-valuetext="formatMetric(resource.p95, resource.key)"
              :class="usageClass(resource.p95, resource.limit)"
              :value="Math.min(resource.p95, resource.limit)" :max="resource.limit"
            />
          </td>
        </tr>
        <tr>
          <th scope="row">{{ t('resourceProfiles.maximum') }}</th>
          <td v-for="resource in resources" :key="resource.key">
            <span :class="{ 'resource-limit-exceeded': resource.limit && resource.maximum !== undefined && resource.maximum > resource.limit }">
              {{ formatMetric(resource.maximum, resource.key) }}
            </span>
          </td>
        </tr>
      </template>
    </AppTable>
    <p v-if="enabled && loading" class="meta resource-status" role="status">{{ t('common.loading') }}</p>
    <p v-else-if="enabled && !profile" class="meta resource-status" role="status">
      {{ t(failed ? 'resourceProfiles.unavailable' : 'resourceProfiles.noData') }}
    </p>
    <div v-if="profile" class="resource-footer">
      <div class="resource-signals">
        <AppStatusBadge v-if="profile.signals.oom_kills_total > 0" variant="error" filled>{{ t('resourceProfiles.oom', { count: profile.signals.oom_kills_total }) }}</AppStatusBadge>
        <AppStatusBadge v-if="profile.usage.cpu_throttled_ratio > 0.15" variant="warning" filled>{{ t('resourceProfiles.throttled') }}</AppStatusBadge>
        <AppStatusBadge v-if="profile.signals.mem_trend === 'MONOTONIC_GROWTH' || profile.signals.leaking_containers.length > 0" variant="error" filled>{{ t('resourceProfiles.memoryLeak') }}</AppStatusBadge>
        <AppStatusBadge v-if="profile.signals.mem_skew_ratio > 2 || profile.signals.cpu_skew_ratio > 2" variant="warning" filled>{{ t('resourceProfiles.replicaSkew') }}</AppStatusBadge>
      </div>
      <AppButton v-if="assistant.enabled && serviceReference?.type === 'service'" class="resource-analyze" variant="secondary" compact :disabled="assistant.pending" @click="analyze">{{ t('resourceProfiles.analyze') }}</AppButton>
    </div>
  </AppPanel>
</template>

<style scoped>
.resource-profile { overflow: visible; }
.resource-profile :deep(.resource-profile-header) {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 8px;
}
.resource-profile h3 { margin: 0; font-size: 1rem; }
.resource-per-replica { font-size: .76rem; }
.resource-window { display: flex; align-items: center; gap: 7px; color: var(--muted); font-size: .76rem; }
.resource-window :deep(.app-select) { min-width: 72px; --app-select-height: 28px; }
.resource-window :deep(.app-select > summary) { padding: 3px 7px; font-size: .76rem; }
.resource-window :deep(.app-select-menu) { right: 0; left: auto; }
.resource-label-column { width: 30%; }
.resource-profile :deep(.app-table th),
.resource-profile :deep(.app-table td) { padding: 6px 8px 6px 0; }
.resource-profile :deep(.app-table td) { font-variant-numeric: tabular-nums; }
.resource-metric-label { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 8px; }
.resource-profile progress { display: block; width: 100%; height: 5px; margin-top: 4px; accent-color: var(--accent); }
.resource-profile progress.resource-near-limit { accent-color: var(--warning); }
.resource-profile progress.resource-over-limit { accent-color: var(--error); }
.resource-limit-exceeded { color: var(--error); font-weight: 600; }
.resource-status { margin: 8px 0 0; }
.resource-footer { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.resource-footer:has(.app-status-badge, .resource-analyze) { margin-top: 10px; }
.resource-signals { display: flex; flex-wrap: wrap; gap: 6px; }
.resource-analyze { margin-inline-start: auto; }
</style>
