<script setup lang="ts" generic="T extends string | number, Multiple extends boolean = false">
import { formatNumber, locale, t } from "../../i18n";
import { computed, ref } from "vue";
import { AppMultiSelect, type AppSelectOption } from "@swarm-deploy/uikit/source";

type ModelValue = Multiple extends true ? T[] : T;

const props = defineProps<{
  modelValue: ModelValue;
  multiple?: Multiple & boolean;
  options: AppSelectOption<T>[];
  resetOption?: AppSelectOption<T>;
  label: string;
  placeholder?: string;
  heading?: string;
  selectionLabel?: string;
  searchable?: boolean;
  searchLabel?: string;
  searchPlaceholder?: string;
  emptyMessage?: string;
  descriptive?: boolean;
}>();
const emit = defineEmits<{ "update:modelValue": [value: ModelValue] }>();
const select = ref<{ close(): void; dismiss(): boolean } | null>(null);
const selection = computed(() => {
  if (props.selectionLabel) return props.selectionLabel;
  return Array.isArray(props.modelValue) && props.modelValue.length > 2
    ? t("common.selected", { count: formatNumber(props.modelValue.length) })
    : undefined;
});

defineExpose({
  close: () => select.value?.close(),
  dismiss: () => select.value?.dismiss() ?? false,
});
</script>

<template>
  <AppMultiSelect
    ref="select"
    v-bind="props"
    :locale="locale()"
    :selection-label="selection"
    :clear-label="t('common.clear')"
    :search-label="searchLabel ?? t('common.searchOptions')"
    :search-placeholder="searchPlaceholder ?? t('common.search')"
    :empty-message="emptyMessage ?? t('common.noMatchingOptions')"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <template v-if="$slots.icon" #icon><slot name="icon" /></template>
  </AppMultiSelect>
</template>

<style scoped>
.app-select {
  --sd-select-accent: var(--interactive-primary);
  --sd-select-hover: var(--surface-hover-soft);
  --sd-select-shadow: var(--shadow-popover);
}
</style>
