<script setup lang="ts">
import { computed, useId } from "vue";
import type { CronFieldFilter } from "../../api/cron";
import { t } from "../../i18n";
import AppSelect from "../common/AppSelect.vue";

const props = defineProps<{ suggestions?: string[] }>();
const model = defineModel<CronFieldFilter>({ required: true });
const types = ["string", "number", "boolean"] as const;
const options = computed(() => types.map((value) => ({ value, label: t(`cron.fieldTypes.${value}`) })));
const type = computed(() => model.value.field_type || "string");
const explicitEmpty = computed(() => model.value.field_value === "");
const datalistID = useId();

function setType(field_type: typeof types[number]) {
  model.value = {
    ...model.value,
    field_type: field_type === "string" ? undefined : field_type,
    field_value: explicitEmpty.value && field_type !== "string" ? undefined : model.value.field_value,
  };
}

function setValue(field_value: string) {
  model.value = { ...model.value, field_value: field_value === "" ? undefined : field_value };
}
</script>

<template>
  <label class="events-filter-field cron-field">
    {{ t('cron.fieldName') }}
    <input
      :value="model.field_name ?? ''"
      :list="props.suggestions?.length ? datalistID : undefined"
      @input="model = { ...model, field_name: ($event.target as HTMLInputElement).value || undefined }"
    />
    <datalist v-if="props.suggestions?.length" :id="datalistID">
      <option v-for="name in props.suggestions" :key="name" :value="name" />
    </datalist>
  </label>
  <div class="events-filter-field cron-field">
    <span aria-hidden="true">{{ t('cron.fieldType') }}</span>
    <AppSelect :model-value="type" :label="t('cron.fieldType')" :options="options" @update:model-value="setType" />
  </div>
  <div class="cron-field">
    <label class="events-filter-field cron-field">
      {{ t('cron.fieldValue') }}
      <input :value="model.field_value ?? ''" :disabled="explicitEmpty" @input="setValue(($event.target as HTMLInputElement).value)" />
    </label>
    <label v-if="type === 'string'" class="meta cron-empty-field">
      <input type="checkbox" :checked="explicitEmpty" @change="model = { ...model, field_value: ($event.target as HTMLInputElement).checked ? '' : undefined }" />
      {{ t('cron.matchEmpty') }}
    </label>
  </div>
</template>
