<script setup lang="ts">
import type { RouteLocationRaw } from "vue-router";
import type { CronJob, CronRun } from "../../api/cron";
import { t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import { runStatus, statusVariant } from "./cronPresentation";

defineProps<{ jobs: CronJob[]; runLink: (id: string) => RouteLocationRaw }>();
const emit = defineEmits<{ launch: [jobID: string] }>();

function lastRunTime(run: CronRun) {
  return formatDate(run.finished_at ?? run.started_at ?? run.created_at);
}
</script>

<template>
  <AppTable v-if="jobs.length" :aria-label="t('cron.jobs')" min-width="860px" table-class="cron-table cron-jobs-table">
    <template #head>
      <tr>
        <th scope="col">{{ t('cron.jobService') }}</th>
        <th scope="col">{{ t('cron.schedule') }}</th>
        <th scope="col">{{ t('cron.lastRun') }}</th>
        <th scope="col">{{ t('cron.nextDue') }}</th>
        <th scope="col"><span class="sr-only">{{ t('cron.actions') }}</span></th>
      </tr>
    </template>
    <tr v-for="job in jobs" :key="job.job_id">
      <td class="cron-job-name">
        <RouterLink class="service-inline-link" :to="{ name: 'cron-runs', query: { job_id: job.job_id } }">{{ job.service_name || job.job_id }}</RouterLink>
        <span v-if="job.stack_name" class="meta">{{ job.stack_name }}</span>
      </td>
      <td :data-label="t('cron.schedule')">
        <div class="cron-cell-stack">
          <code>{{ job.schedule_expr }}</code>
          <span class="meta">{{ job.effective_tz }}</span>
        </div>
      </td>
      <td :data-label="t('cron.lastRun')">
        <RouterLink v-if="job.last_run" :to="runLink(job.last_run.run_id)" class="cron-cell-stack service-inline-link">
          <AppStatusBadge :variant="statusVariant(job.last_run.status)">{{ runStatus(job.last_run.status) }}</AppStatusBadge>
          <span class="meta">{{ lastRunTime(job.last_run) }}</span>
        </RouterLink>
        <span v-else>{{ t('common.notApplicable') }}</span>
      </td>
      <td :data-label="t('cron.nextDue')">{{ formatDate(job.next_due_at ?? job.next_due_times[0]) }}</td>
      <td class="cron-table-actions">
        <AppButton compact variant="secondary" @click="emit('launch', job.job_id)">{{ t('cron.runNow') }}</AppButton>
      </td>
    </tr>
  </AppTable>
  <AppTableEmpty v-else :message="t('cron.noJobs')" />
</template>

<style scoped>
.cron-job-name .meta {
  display: block;
}

@media (max-width: 700px) {
  :deep(.app-table-scroll) { overflow: visible; }
  :deep(.cron-jobs-table) { min-width: 0 !important; table-layout: fixed; }
  :deep(.cron-jobs-table thead) {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
  :deep(.cron-jobs-table tbody tr) {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px 12px;
    padding: 12px 16px;
    border-bottom: 1px solid var(--border-subtle);
  }
  :deep(.cron-jobs-table tbody td) {
    min-width: 0;
    padding: 0;
    border: 0;
    overflow-wrap: anywhere;
  }
  :deep(.cron-jobs-table tbody td[data-label]::before) {
    display: block;
    margin-bottom: 3px;
    color: var(--muted);
    font-size: .7rem;
    content: attr(data-label);
  }
  .cron-job-name { grid-column: 1 / -1; }
  .cron-table-actions { align-self: end; }
}
</style>
