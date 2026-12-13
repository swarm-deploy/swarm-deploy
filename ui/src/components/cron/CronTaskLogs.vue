<script setup lang="ts">
import { onMounted, ref } from "vue";
import { fetchCronTaskLogs, type CronTaskLogs } from "../../api/cron";
import { enumLabel, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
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
    <div class="cron-actions" role="status">
      <AppStatusBadge :variant="logs.availability === 'available' ? 'success' : 'warning'">
        {{ enumLabel('cron.logsAvailability', logs.availability) }}
      </AppStatusBadge>
      <span v-if="logs.reason">{{ enumLabel('cron.reasons', logs.reason) }}</span>
      <span v-if="logs.truncated">{{ t('cron.logsTruncated') }}</span>
    </div>
    <AppTable v-if="logs.lines.length" :aria-label="t('cron.taskLogs')" table-class="cron-table" min-width="420px">
      <template #head>
        <tr><th scope="col">{{ t('common.time') }}</th><th scope="col">{{ t('cron.stream') }}</th><th scope="col">{{ t('cron.logText') }}</th></tr>
      </template>
      <tr v-for="(line, index) in logs.lines" :key="index">
        <td><time :datetime="line.timestamp">{{ formatDate(line.timestamp) }}</time></td>
        <td>{{ line.stream }}</td>
        <td><pre class="cron-source">{{ line.text }}</pre></td>
      </tr>
    </AppTable>
    <AppTableEmpty v-else-if="logs.availability === 'available'" :message="t('cron.noLogLines')" />
  </div>
</template>
