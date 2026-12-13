<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { CronFieldFilter, CronListRunsParams } from "../../api/cron";
import { enumLabel, t } from "../../i18n";
import AppButton from "../common/AppButton.vue";
import AppFilterPanel from "../common/AppFilterPanel.vue";
import AppSelect from "../common/AppSelect.vue";
import CronFieldFilterInputs from "./CronFieldFilter.vue";
import { cronFiltersError, runStatus, runStatuses, triggerSources } from "./cronPresentation";

const props = defineProps<{ filters: CronListRunsParams }>();
const emit = defineEmits<{ apply: [filters: CronListRunsParams] }>();

const draft = ref<CronListRunsParams>({});
const field = ref<CronFieldFilter>({});
const error = ref("");
const statusOptions = computed(() => runStatuses.map((value) => ({ value, label: runStatus(value) })));
const sourceOptions = computed(() => triggerSources.map((value) => ({ value, label: enumLabel("cron.sources", value) })));
const activeCount = computed(() => Object.entries(props.filters).filter(([key, value]) => (
  !["field_type", "field_value", "page_size"].includes(key) && value !== undefined
)).length);

watch(() => props.filters, ({ field_name, field_type, field_value, ...filters }) => {
  draft.value = filters;
  field.value = { field_name, field_type, field_value };
  error.value = "";
}, { immediate: true });

function localTime(value?: string) {
  if (!value) return "";
  const time = new Date(value);
  if (!Number.isFinite(time.valueOf())) return "";
  return new Date(time.valueOf() - time.getTimezoneOffset() * 60_000).toISOString().slice(0, 19);
}

function changeTime(key: "from" | "to", event: Event) {
  const value = (event.target as HTMLInputElement).value;
  const time = Date.parse(value);
  draft.value[key] = Number.isFinite(time) ? new Date(time).toISOString() : value || undefined;
}

function apply() {
  error.value = cronFiltersError({ ...draft.value, ...field.value });
  if (!error.value) emit("apply", { ...draft.value, ...field.value });
}

function clear() {
  draft.value = {};
  field.value = {};
  error.value = "";
  emit("apply", {});
}
</script>

<template>
  <form @submit.prevent="apply">
    <AppFilterPanel panel-id="cron-run-filters" :active-count="activeCount" :columns="4">
      <label class="events-filter-field cron-field">
        {{ t('cron.from') }}
        <input type="datetime-local" step="1" :value="localTime(draft.from)" @change="changeTime('from', $event)" />
      </label>
      <label class="events-filter-field cron-field">
        {{ t('cron.to') }}
        <input type="datetime-local" step="1" :value="localTime(draft.to)" @change="changeTime('to', $event)" />
      </label>
      <label class="events-filter-field cron-field">
        {{ t('cron.stack') }}
        <input v-model.trim="draft.stack_name" />
      </label>
      <label class="events-filter-field cron-field">
        {{ t('cron.serviceName') }}
        <input v-model.trim="draft.service_name" />
      </label>
      <label class="events-filter-field cron-field">
        {{ t('cron.jobID') }}
        <input v-model.trim="draft.job_id" />
      </label>
      <div class="events-filter-field cron-field">
        <span aria-hidden="true">{{ t('common.status') }}</span>
        <AppSelect
          :model-value="draft.status ?? []" multiple :options="statusOptions"
          :label="t('common.status')" :placeholder="t('cron.any')"
          @update:model-value="draft.status = $event"
        />
      </div>
      <div class="events-filter-field cron-field">
        <span aria-hidden="true">{{ t('cron.source') }}</span>
        <AppSelect
          :model-value="draft.source ?? []" multiple :options="sourceOptions"
          :label="t('cron.source')" :placeholder="t('cron.any')"
          @update:model-value="draft.source = $event"
        />
      </div>
      <CronFieldFilterInputs v-model="field" />
      <div class="cron-actions cron-filter-actions">
        <AppButton type="submit" compact>{{ t('cron.applyFilters') }}</AppButton>
        <AppButton compact variant="secondary" @click="clear">{{ t('cron.clearFilters') }}</AppButton>
        <span v-if="error" role="alert">{{ error }}</span>
      </div>
    </AppFilterPanel>
  </form>
</template>
