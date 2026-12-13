<script setup lang="ts">
import type { RouteLocationRaw } from "vue-router";
import type { CronJob, CronRun } from "../../api/cron";
import { t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import { displaySchedule, runStatus, statusVariant } from "./cronPresentation";

defineProps<{ jobs: CronJob[]; runLink: (id: string) => RouteLocationRaw; launching: boolean }>();
const emit = defineEmits<{ launch: [jobID: string] }>();

function lastRunTime(run: CronRun) {
  return formatDate(run.finished_at ?? run.started_at ?? run.created_at);
}
</script>

<template>
  <AppTable v-if="jobs.length" :aria-label="t('cron.jobs')" min-width="860px" table-class="cron-table cron-responsive-table">
    <template #head>
      <tr>
        <th class="cron-desktop-cell" scope="col">{{ t('common.service') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('cron.schedule') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('cron.lastRun') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('cron.nextDue') }}</th>
        <th class="cron-desktop-cell" scope="col"><span class="sr-only">{{ t('cron.actions') }}</span></th>
        <th class="cron-mobile-cell" scope="col">{{ t('common.service') }}</th>
      </tr>
    </template>
    <tr v-for="job in jobs" :key="job.job_id">
      <td class="cron-desktop-cell cron-job-name">
        <RouterLink class="service-inline-link" :to="{ name: 'cron-runs', query: { job_id: job.job_id } }">{{ job.service_name || job.job_id }}</RouterLink>
        <span v-if="job.stack_name" class="meta">{{ job.stack_name }}</span>
      </td>
      <td class="cron-desktop-cell">
        <div class="cron-cell-stack">
          <code>{{ displaySchedule(job.schedule_expr) }}</code>
          <span class="meta">{{ job.effective_tz }}</span>
        </div>
      </td>
      <td class="cron-desktop-cell">
        <RouterLink v-if="job.last_run" :to="runLink(job.last_run.run_id)" class="cron-cell-stack service-inline-link">
          <AppStatusBadge :variant="statusVariant(job.last_run.status)">{{ runStatus(job.last_run.status) }}</AppStatusBadge>
          <span class="meta">{{ lastRunTime(job.last_run) }}</span>
        </RouterLink>
        <span v-else>{{ t('common.notApplicable') }}</span>
      </td>
      <td class="cron-desktop-cell">{{ formatDate(job.next_due_at ?? job.next_due_times[0]) }}</td>
      <td class="cron-desktop-cell cron-table-actions">
        <AppButton compact variant="secondary" :disabled="launching" @click="emit('launch', job.job_id)">{{ t('cron.runNow') }}</AppButton>
      </td>
      <td class="cron-mobile-cell">
        <div class="cron-mobile-summary">
          <div class="cron-mobile-heading">
            <strong><RouterLink class="service-inline-link" :to="{ name: 'cron-runs', query: { job_id: job.job_id } }">{{ job.service_name || job.job_id }}</RouterLink></strong>
            <span v-if="job.stack_name">{{ job.stack_name }}</span>
          </div>
          <dl class="cron-mobile-details">
            <div><dt>{{ t('cron.schedule') }}:</dt><dd><code>{{ displaySchedule(job.schedule_expr) }}</code> · {{ job.effective_tz }}</dd></div>
            <div><dt>{{ t('cron.lastRun') }}:</dt><dd><RouterLink v-if="job.last_run" :to="runLink(job.last_run.run_id)" class="service-inline-link">{{ lastRunTime(job.last_run) }}</RouterLink><template v-else>{{ t('common.notApplicable') }}</template></dd></div>
            <div><dt>{{ t('cron.lastRunStatus') }}:</dt><dd><AppStatusBadge v-if="job.last_run" :variant="statusVariant(job.last_run.status)">{{ runStatus(job.last_run.status) }}</AppStatusBadge><template v-else>{{ t('common.notApplicable') }}</template></dd></div>
            <div><dt>{{ t('cron.nextDue') }}:</dt><dd>{{ formatDate(job.next_due_at ?? job.next_due_times[0]) }}</dd></div>
          </dl>
          <div><AppButton compact variant="secondary" :disabled="launching" @click="emit('launch', job.job_id)">{{ t('cron.runNow') }}</AppButton></div>
        </div>
      </td>
    </tr>
  </AppTable>
  <AppTableEmpty v-else :message="t('cron.noJobs')" />
</template>

<style scoped>
.cron-job-name .meta {
  display: block;
}

</style>
