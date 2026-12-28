<script setup lang="ts">
import { AppFilterPanel } from "@swarm-deploy/uikit/source";
import { formatNumber, t } from "../../i18n";

defineProps<{
  panelId: string;
  activeCount: number;
  columns: number;
}>();
</script>

<template>
  <AppFilterPanel
    class="services-header events-header"
    :panel-id="panelId"
    :columns="columns"
    :toggle-label="t('common.activeFilters', { count: formatNumber(activeCount) })"
  >
    <template #before><slot name="before" /></template>
    <slot />
    <template #after><slot name="after" /></template>
  </AppFilterPanel>
</template>

<style scoped>
.events-header :deep(.events-filter-icon) {
  width: 17px;
  height: 17px;
  flex: 0 0 17px;
  color: var(--muted);
  fill: none;
  stroke: currentColor;
  stroke-width: 1.6;
  stroke-linecap: round;
  stroke-linejoin: round;
  pointer-events: none;
}
</style>
