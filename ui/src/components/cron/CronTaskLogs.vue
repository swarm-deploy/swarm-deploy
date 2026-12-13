<script setup lang="ts">
import { onMounted, ref } from "vue";
import { fetchCronTaskLogs, type CronTaskLogs } from "../../api/cron";
import { enumLabel, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronErrorNotice from "./CronErrorNotice.vue";

const props = defineProps<{ runID: string; taskID: string; lastReconcile?: string }>();
const logs = ref<CronTaskLogs>();
const error = ref<unknown>();
const loading = ref(false);

async function load() {
  loading.value = true;
  error.value = undefined;
  try {
    logs.value = await fetchCronTaskLogs(props.runID, props.taskID, 200);
  } catch (failure) {
    error.value = failure;
  } finally {
    loading.value = false;
  }
}
onMounted(load);
</script>

<template>
  <AppTableEmpty v-if="loading" role="status" :message="t('cron.loadingLogs')" />
  <CronErrorNotice v-else-if="error" :error="error" :retry="load" :last-reconcile="lastReconcile" />
  <div v-else-if="logs" class="cron-content">
    <p v-if="logs.availability !== 'available'" role="status">{{ logs.reason ? enumLabel('cron.reasons', logs.reason) : enumLabel('cron.logsAvailability', logs.availability) }}</p>
    <p v-if="logs.truncated" class="meta" role="status">{{ t('cron.logsTruncated') }}</p>

    <div
      v-if="logs.lines.length"
      class="cron-log-viewer cron-log-viewer--wrap"
      role="region"
      :aria-label="t('cron.taskLogs')"
      tabindex="0"
    >
      <ol class="cron-log-list">
        <li v-for="(line, index) in logs.lines" :key="index" class="cron-log-line">
          <time class="cron-log-time" :datetime="line.timestamp">{{ formatDate(line.timestamp) }}</time>
          <span class="cron-log-stream" :class="{ 'cron-log-stream--stderr': line.stream === 'stderr' }">{{ line.stream }}</span>
          <span class="cron-log-text">{{ line.text }}</span>
        </li>
      </ol>
    </div>
    <AppTableEmpty v-else-if="logs.availability === 'available'" :message="t('cron.noLogLines')" />
  </div>
</template>
