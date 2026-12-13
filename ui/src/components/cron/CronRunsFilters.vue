<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { CronFieldFilter, CronJob, CronListRunsParams } from "../../api/cron";
import { enumLabel, formatNumber, t } from "../../i18n";
import AppButton from "../common/AppButton.vue";
import AppFilterPanel from "../common/AppFilterPanel.vue";
import AppSelect from "../common/AppSelect.vue";
import CronFieldFilterInputs from "./CronFieldFilter.vue";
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
const field = ref<CronFieldFilter>({});
const error = ref("");
const advancedOpen = ref(false);
const selectedPreset = ref<PeriodPreset>("all");
const lastPresetFrom = ref<string>();

const periodOptions = computed(() => [
  { value: "all" as const, label: t("cron.allTime") },
  { value: "1h" as const, label: t("cron.lastHour") },
  { value: "6h" as const, label: t("cron.lastSixHours") },
  { value: "24h" as const, label: t("cron.lastDay") },
  { value: "168h" as const, label: t("cron.lastWeek") },
  { value: "custom" as const, label: t("cron.customPeriod") },
]);

const stackOptions = computed(() => {
  const names = new Set(props.jobs.map((job) => job.stack_name).filter(Boolean));
  if (props.filters.stack_name) names.add(props.filters.stack_name);
  return [...names].sort((left, right) => left.localeCompare(right)).map((value) => ({ value, label: value }));
});

const jobOptions = computed(() => {
  const selectedStack = draft.value.stack_name;
  const list = props.jobs
    .filter((job) => !selectedStack || job.stack_name === selectedStack)
    .map((job) => ({
      value: job.job_id,
      label: job.service_name || job.job_id,
      description: selectedStack ? undefined : job.stack_name,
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
const outputFieldSuggestions = computed(() => [...new Set(
  props.jobs.flatMap((job) => job.last_run?.spec_summary?.output_fields ?? []),
)].sort());

const advancedCount = computed(() => {
  let count = 0;
  if (selectedPreset.value === "custom") count++;
  if (props.filters.field_name !== undefined || props.filters.field_value !== undefined || props.filters.field_type) count++;
  return count;
});

const activeCount = computed(() => Object.entries(props.filters).filter(([key, value]) => (
  !["field_type", "field_value", "page_size"].includes(key) && value !== undefined
)).length);

watch(() => props.filters, ({ field_name, field_type, field_value, ...rest }) => {
  draft.value = { ...rest };
  field.value = { field_name, field_type, field_value };
  error.value = "";
  if (!rest.from && !rest.to) {
    selectedPreset.value = "all";
  } else if (rest.from && !rest.to && rest.from === lastPresetFrom.value) {
    // Keep the user-selected relative preset active across URL updates.
  } else {
    selectedPreset.value = "custom";
    advancedOpen.value = true;
  }
  if (field_name !== undefined || field_value !== undefined || field_type) {
    advancedOpen.value = true;
  }
}, { immediate: true });

function emitCurrent() {
  error.value = cronFiltersError({ ...draft.value, ...field.value });
  if (!error.value) emit("apply", { ...draft.value, ...field.value });
}

function selectPeriod(value: PeriodPreset) {
  selectedPreset.value = value;
  if (value === "custom") {
    advancedOpen.value = true;
    return;
  }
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

function selectStack(value: string) {
  draft.value.stack_name = value || undefined;
  if (value && draft.value.job_id) {
    const job = props.jobs.find((item) => item.job_id === draft.value.job_id);
    if (job && job.stack_name !== value) draft.value.job_id = undefined;
  }
  if (value && draft.value.service_name) {
    const job = props.jobs.find((item) => item.service_name === draft.value.service_name);
    if (job && job.stack_name !== value) draft.value.service_name = undefined;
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

function localTime(value?: string) {
  if (!value) return "";
  const time = new Date(value);
  if (!Number.isFinite(time.valueOf())) return "";
  return new Date(time.valueOf() - time.getTimezoneOffset() * 60_000).toISOString().slice(0, 19);
}

function changeTime(key: "from" | "to", event: Event) {
  const value = (event.target as HTMLInputElement).value;
  const time = Date.parse(value);
  selectedPreset.value = "custom";
  lastPresetFrom.value = undefined;
  draft.value[key] = Number.isFinite(time) ? new Date(time).toISOString() : value || undefined;
}

function applyAdvanced() {
  lastPresetFrom.value = undefined;
  emitCurrent();
}

function clear() {
  draft.value = {};
  field.value = {};
  error.value = "";
  selectedPreset.value = "all";
  lastPresetFrom.value = undefined;
  emit("apply", {});
}
</script>

<template>
  <AppFilterPanel panel-id="cron-run-filters" :active-count="activeCount" :columns="5">
    <AppSelect
      :model-value="selectedPreset"
      :options="periodOptions"
      :label="t('cron.period')"
      @update:model-value="selectPeriod"
    />
    <AppSelect
      :model-value="draft.stack_name ?? ''"
      :options="stackOptions"
      :reset-option="{ value: '', label: t('cron.allStacks') }"
      :label="t('cron.stack')"
      searchable
      :search-label="t('common.searchStacks')"
      :search-placeholder="t('common.searchStacks')"
      :empty-message="t('common.noMatchingStacks')"
      @update:model-value="selectStack"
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
        <AppButton compact variant="secondary" :aria-expanded="advancedOpen" @click="advancedOpen = !advancedOpen">
          {{ advancedCount ? t('cron.moreFiltersCount', { count: formatNumber(advancedCount) }) : t('cron.moreFilters') }}
        </AppButton>
        <AppButton v-if="activeCount" compact variant="secondary" @click="clear">{{ t('cron.clearFilters') }}</AppButton>
      </div>

      <form v-if="advancedOpen" class="cron-advanced-panel" @submit.prevent="applyAdvanced">
        <label class="events-filter-field cron-field">
          {{ t('cron.from') }}
          <input type="datetime-local" step="1" :value="localTime(draft.from)" @change="changeTime('from', $event)" />
        </label>
        <label class="events-filter-field cron-field">
          {{ t('cron.to') }}
          <input type="datetime-local" step="1" :value="localTime(draft.to)" @change="changeTime('to', $event)" />
        </label>
        <CronFieldFilterInputs v-model="field" :suggestions="outputFieldSuggestions" />
        <div class="cron-actions cron-filter-actions">
          <AppButton type="submit" compact>{{ t('cron.applyFilters') }}</AppButton>
          <AppButton compact variant="secondary" @click="clear">{{ t('cron.clearFilters') }}</AppButton>
          <span v-if="error" class="cron-error-text" role="alert">{{ error }}</span>
        </div>
      </form>
    </template>
  </AppFilterPanel>
</template>
