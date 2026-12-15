<script setup lang="ts">
import { computed, ref } from "vue";
import type { AssistantNavigation } from "../../api/types";
import { t } from "../../i18n";
import CronRunsDrawer from "../cron/CronRunsDrawer.vue";

const props = defineProps<{ items: AssistantNavigation[] }>();
const destinations = computed(() => props.items.filter((item) => item.type === "cron_history" && item.service));
const history = ref<AssistantNavigation>();
</script>

<template>
  <div v-if="destinations.length" class="assistant-navigation">
    <button
      v-for="item in destinations"
      :key="`${item.type}:${item.stack}:${item.service}:${item.run_id}`"
      type="button"
      aria-haspopup="dialog"
      @click="history = item"
    >
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path d="M3 11a9 9 0 1 1 2.45 7.24M3 5v6h6M12 7v5l3 2" />
      </svg>
      {{ t('cron.historyLink') }}
    </button>
  </div>
  <Teleport to="body">
    <CronRunsDrawer
      v-if="history"
      :service-name="history.service"
      :stack-name="history.stack || ''"
      :full-name="history.stack ? `${history.stack}_${history.service}` : history.service"
      :initialRunID="history.run_id"
      :revision="0"
      @close="history = undefined"
    />
  </Teleport>
</template>

<style scoped>
.assistant-navigation {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 11px;
}

.assistant-navigation button {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-height: 36px;
  padding: 0 14px 0 12px;
  border: 0;
  border-radius: 18px;
  background: var(--accent-muted);
  color: var(--accent-strong);
  font-size: 0.82rem;
  font-weight: 600;
}

.assistant-navigation button:hover {
  background: var(--surface-selected-strong);
  filter: none;
}

.assistant-navigation button:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 3px;
}

.assistant-navigation svg {
  width: 17px;
  height: 17px;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.8;
  stroke-linecap: round;
  stroke-linejoin: round;
}
</style>
