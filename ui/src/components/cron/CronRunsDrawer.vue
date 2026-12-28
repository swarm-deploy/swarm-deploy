<script setup lang="ts">
import { computed, ref } from "vue";
import { fetchCronRuns, type CronListRunsParams } from "../../api/cron";
import { t } from "../../i18n";
import { AppDrawer, AppTableEmpty } from "@swarm-deploy/uikit/source";
import AppPagination from "../common/AppPagination.vue";
import CronErrorNotice from "./CronErrorNotice.vue";
import CronRunsTable from "./CronRunsTable.vue";
import "./cron.css";

const props = defineProps<{
  serviceName: string;
  fullName: string;
  stackName: string;
  revision: number;
  initialRunID?: string;
}>();

const emit = defineEmits<{ close: [] }>();
const query = computed<CronListRunsParams>(() => ({ service_name: props.fullName, stack_name: props.stackName || undefined }));
const lastReconcile = ref<string>();

async function loadRuns(filters: CronListRunsParams, cursor?: string) {
  const page = await fetchCronRuns({ ...filters, cursor });
  if (page.last_reconcile_at) lastReconcile.value = page.last_reconcile_at;
  return { items: page.runs, nextCursor: page.next_cursor, metadata: { gaps: page.schedule_gaps } };
}
</script>

<template>
  <AppDrawer open labelledby="cron-history-title" mobile-fullscreen @close="emit('close')" :close-label="t('common.closeModal')">
    <template #title>
      <div class="cron-history-drawer-title">
        <span>{{ t('cron.historyLink') }}<template v-if="stackName"> · {{ stackName }}</template></span>
        <h2 id="cron-history-title" :title="fullName">{{ serviceName }}</h2>
      </div>
    </template>

    <div class="cron-content cron-drawer-body">
      <AppPagination :key="revision" :query="query" :load-page="loadRuns" :label="t('cron.runsPagination')" hide-when-empty>
        <template #default="{ items, loading, error, errorCause, metadata, retry }">
          <AppTableEmpty v-if="loading" role="status" :message="t('common.loading')" />
          <CronErrorNotice v-else-if="error" :error="errorCause" :retry="retry" :last-reconcile="lastReconcile" />
          <CronRunsTable v-else :runs="items" :gaps="metadata?.gaps ?? []" :initialRunID="initialRunID" />
        </template>
      </AppPagination>
    </div>
  </AppDrawer>
</template>
