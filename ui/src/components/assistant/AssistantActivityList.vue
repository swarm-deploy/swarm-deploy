<script setup lang="ts">
import { reactive, useId } from "vue";

import type { AssistantActivity } from "../../api/types";
import { formatNumber, t } from "../../i18n";
import { formatDecimal } from "../../utils/format";

defineProps<{ items: AssistantActivity[]; progress?: string }>();

const listID = useId();
const expanded = reactive(new Set<string>());
const statusPaths = {
  completed: "m4 8 3 3 5-6",
  failed: "m5 5 6 6m0-6-6 6",
  cancelled: "M5 5h6v6H5z",
};

function toggle(id: string) {
  if (expanded.has(id)) expanded.delete(id);
  else expanded.add(id);
}

function formatArguments(item: AssistantActivity): string {
  // API arguments are objects. Sort their names for a stable signature across snapshots.
  const values = Object.keys(item.arguments).sort().reverse().map((name) =>
    `${name}=${JSON.stringify(item.arguments[name])}`,
  );
  return `${item.tool}(${values.join(", ")})`;
}

function formatDuration(ms: number): string {
  return ms < 1000
    ? t("common.ms", { count: formatNumber(ms) })
    : t("common.seconds", { count: formatDecimal(ms / 1000, 1) });
}
</script>

<template>
  <details v-if="items.length" class="assistant-activity-details" :class="{ 'assistant-activity-pending': progress }">
    <summary v-if="progress" :aria-label="t('assistant.activity') + ' · ' + progress">
      <span class="assistant-activity-live" role="status">
        <span class="assistant-activity-spinner" aria-hidden="true" />
        <span class="assistant-activity-progress">{{ progress }}</span>
      </span>
    </summary>
    <summary v-else>{{ t("assistant.activity") }}</summary>
    <ul class="assistant-activity-list">
      <li v-for="item in items" :key="item.id">
        <button
          type="button"
          class="assistant-activity-row"
          :aria-expanded="expanded.has(item.id)"
          :aria-controls="listID + '-' + item.id"
          @click="toggle(item.id)"
        >
          <span v-if="item.status === 'in_progress'" class="assistant-activity-spinner" aria-hidden="true" />
          <svg
            v-else
            :class="'assistant-activity-icon--' + item.status"
            class="assistant-activity-icon"
            viewBox="0 0 16 16"
            aria-hidden="true"
          >
            <path :d="statusPaths[item.status]" />
          </svg>
          <span class="sr-only">{{ t("assistant.activityStatus." + item.status) }}</span>
          <span class="assistant-activity-title">{{ item.title }}</span>
          <span v-if="item.duration_ms != null" class="assistant-activity-duration">{{ formatDuration(item.duration_ms) }}</span>
        </button>
        <code v-show="expanded.has(item.id)" :id="listID + '-' + item.id" class="assistant-activity-arguments">{{ formatArguments(item) }}</code>
      </li>
    </ul>
  </details>
  <div v-else-if="progress" class="assistant-activity-live" role="status">
    <span class="assistant-activity-spinner" aria-hidden="true" />
    <span class="assistant-activity-progress">{{ progress }}</span>
  </div>
</template>
