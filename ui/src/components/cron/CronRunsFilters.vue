<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { CronJob, CronListRunsParams } from "../../api/cron";
import { enumLabel, t } from "../../i18n";
import AppButton from "../common/AppButton.vue";
import AppFilterPanel from "../common/AppFilterPanel.vue";
import AppSelect from "../common/AppSelect.vue";
import { cronFiltersError, runStatus, runStatuses, triggerSources } from "./cronPresentation";

type PeriodPreset = "all" | "1h" | "6h" | "24h" | "168h" | "custom";

const props = defineProps<{ filters: CronListRunsParams; jobs: CronJob[] }>();
const emit = defineEmits<{ apply: [filters: CronListRunsParams] }>();

const presetDurations: Record<Exclude<PeriodPreset, "all" | "custom">, number> = {
  "1h": 60 * 60 * 1000,
  "6h": 6 * 60 * 60 * 1000,
  "24h": 24 * 60 * 60 * 1000,
  "168h": 7 * 24 * 60 * 60 * 1000,
};

const draft = ref<CronListRunsParams>({});
const selectedPreset = ref<PeriodPreset>("all");
const lastPresetFrom = ref<string>();

const periodOptions = computed(() => [
  { value: "all" as const, label: t("cron.allTime") },
  { value: "1h" as const, label: t("cron.lastHour") },
  { value: "6h" as const, label: t("cron.lastSixHours") },
  { value: "24h" as const, label: t("cron.lastDay") },
  { value: "168h" as const, label: t("cron.lastWeek") },
  ...(selectedPreset.value === "custom" ? [{ value: "custom" as const, label: t("cron.customPeriod") }] : []),
]);

const jobOptions = computed(() => {
  const list = props.jobs
    .map((job) => ({
      value: job.job_id,
      label: job.service_name || job.job_id,
      description: job.stack_name || undefined,
      searchText: `${job.service_name} ${job.stack_name} ${job.job_id}`,
    }));
  if (draft.value.job_id && !list.some((item) => item.value === draft.value.job_id)) {
    list.unshift({ value: draft.value.job_id, label: draft.value.job_id, description: undefined, searchText: draft.value.job_id });
  }
  if (!draft.value.job_id && draft.value.service_name && !props.jobs.some((job) => job.service_name === draft.value.service_name)) {
    list.unshift({
      value: `__service__:${draft.value.service_name}`,
      label: draft.value.service_name,
      description: undefined,
      searchText: draft.value.service_name,
    });
  }
  return list;
});

const selectedJobValue = computed(() => {
  if (draft.value.job_id) return draft.value.job_id;
  if (draft.value.service_name) {
    const matched = props.jobs.find((job) => job.service_name === draft.value.service_name);
    return matched ? matched.job_id : `__service__:${draft.value.service_name}`;
  }
  return "";
});

const statusOptions = computed(() => runStatuses.map((value) => ({ value, label: runStatus(value) })));
const sourceOptions = computed(() => triggerSources.map((value) => ({ value, label: enumLabel("cron.sources", value) })));
const activeCount = computed(() => Object.entries(props.filters).filter(([key, value]) => (
  !["field_type", "field_value", "page_size"].includes(key) && value !== undefined
)).length);

watch(() => props.filters, (filters) => {
  draft.value = { ...filters };
  if (!filters.from && !filters.to) {
    selectedPreset.value = "all";
  } else if (filters.from && !filters.to && filters.from === lastPresetFrom.value) {
    // Keep the user-selected relative preset active across URL updates.
  } else {
    selectedPreset.value = "custom";
  }
}, { immediate: true });

function emitCurrent() {
  if (!cronFiltersError(draft.value)) emit("apply", { ...draft.value });
}

function selectPeriod(value: PeriodPreset) {
  selectedPreset.value = value;
  if (value === "custom") return;
  if (value === "all") {
    lastPresetFrom.value = undefined;
    draft.value.from = undefined;
    draft.value.to = undefined;
  } else {
    const from = new Date(Date.now() - presetDurations[value]).toISOString();
    lastPresetFrom.value = from;
    draft.value.from = from;
    draft.value.to = undefined;
  }
  emitCurrent();
}

function selectJob(value: string) {
  if (!value) {
    draft.value.job_id = undefined;
    draft.value.service_name = undefined;
  } else if (value.startsWith("__service__:")) {
    draft.value.job_id = undefined;
    draft.value.service_name = value.slice("__service__:".length);
  } else {
    draft.value.job_id = value;
    draft.value.service_name = undefined;
  }
  emitCurrent();
}

function selectStatuses(values: string[]) {
  draft.value.status = values.length ? values : undefined;
  emitCurrent();
}

function selectSources(values: string[]) {
  draft.value.source = values.length ? values : undefined;
  emitCurrent();
}

function clear() {
  draft.value = {};
  selectedPreset.value = "all";
  lastPresetFrom.value = undefined;
  emit("apply", {});
}
</script>

<template>
  <AppFilterPanel panel-id="cron-run-filters" :active-count="activeCount" :columns="4">
    <AppSelect
      :model-value="selectedPreset"
      :options="periodOptions"
      :label="t('cron.period')"
      @update:model-value="selectPeriod"
    />
    <AppSelect
      :model-value="selectedJobValue"
      :options="jobOptions"
      :reset-option="{ value: '', label: t('cron.allJobs') }"
      :label="t('cron.jobService')"
      searchable
      descriptive
      :search-label="t('common.searchServices')"
      :search-placeholder="t('common.searchServices')"
      :empty-message="t('common.noMatchingServices')"
      @update:model-value="selectJob"
    />
    <AppSelect
      :model-value="draft.status ?? []"
      multiple
      :options="statusOptions"
      :label="t('common.status')"
      :placeholder="t('cron.allStatuses')"
      @update:model-value="selectStatuses"
    />
    <AppSelect
      :model-value="draft.source ?? []"
      multiple
      :options="sourceOptions"
      :label="t('cron.source')"
      :placeholder="t('cron.allSources')"
      @update:model-value="selectSources"
    />

    <template #after>
      <div class="cron-filter-toolbar">
        <AppButton v-if="activeCount" compact variant="secondary" @click="clear">{{ t('cron.clearFilters') }}</AppButton>
      </div>

    </template>
  </AppFilterPanel>
</template>
