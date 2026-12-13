<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { fetchCronTaskLogs, type CronTaskLogs } from "../../api/cron";
import { enumLabel, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppCopyButton from "../common/AppCopyButton.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronErrorNotice from "./CronErrorNotice.vue";

const props = defineProps<{ runID: string; taskID: string; lastReconcile?: string }>();
const logs = ref<CronTaskLogs>();
const error = ref<unknown>();
const loading = ref(false);
const wrapLines = ref(true);

const plainText = computed(() => (logs.value?.lines ?? [])
  .map((line) => `${line.timestamp ? `${line.timestamp} ` : ""}[${line.stream}] ${line.text}`)
  .join("\n"));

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
    <div class="cron-log-toolbar" role="status">
      <div class="cron-actions">
        <AppStatusBadge :variant="logs.availability === 'available' ? 'success' : 'warning'">
          {{ enumLabel('cron.logsAvailability', logs.availability) }}
        </AppStatusBadge>
        <span v-if="logs.reason" class="meta">{{ enumLabel('cron.reasons', logs.reason) }}</span>
        <span v-if="logs.truncated" class="meta">{{ t('cron.logsTruncated') }}</span>
      </div>
      <div v-if="logs.lines.length" class="cron-actions">
        <AppButton compact variant="secondary" :aria-pressed="wrapLines" @click="wrapLines = !wrapLines">
          {{ t('logs.wrap') }}
        </AppButton>
        <AppCopyButton :value="plainText" :label="t('cron.copyLogs')" :copied-label="t('cron.logsCopied')" />
      </div>
    </div>

    <div
      v-if="logs.lines.length"
      class="cron-log-viewer"
      :class="{ 'cron-log-viewer--wrap': wrapLines }"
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
