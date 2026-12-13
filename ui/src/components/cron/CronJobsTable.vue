<script setup lang="ts">
import type { RouteLocationRaw } from "vue-router";
import type { CronJob, CronRun } from "../../api/cron";
import { enumLabel, t } from "../../i18n";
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
  <AppTable v-if="jobs.length" :aria-label="t('cron.jobs')" min-width="860px" table-class="cron-table">
    <template #head>
      <tr>
        <th scope="col">{{ t('cron.jobService') }}</th>
        <th scope="col">{{ t('cron.schedule') }}</th>
        <th scope="col">{{ t('cron.lastRun') }}</th>
        <th scope="col">{{ t('cron.lastSuccess') }}</th>
        <th scope="col">{{ t('cron.nextDue') }}</th>
        <th scope="col">{{ t('common.status') }}</th>
        <th scope="col"><span class="sr-only">{{ t('cron.actions') }}</span></th>
      </tr>
    </template>
    <tr v-for="job in jobs" :key="job.job_id">
      <th scope="row">
        <RouterLink :to="{ name: 'cron-runs', query: { job_id: job.job_id } }">{{ job.service_name || job.job_id }}</RouterLink>
        <span v-if="job.stack_name" class="meta">{{ job.stack_name }}</span>
      </th>
      <td>
        <div class="cron-cell-stack">
          <code>{{ job.schedule_expr }}</code>
          <span class="meta">{{ job.effective_tz }}</span>
        </div>
      </td>
      <td>
        <RouterLink v-if="job.last_run" :to="runLink(job.last_run.run_id)" class="cron-cell-stack">
          <AppStatusBadge :variant="statusVariant(job.last_run.status)">{{ runStatus(job.last_run.status) }}</AppStatusBadge>
          <span class="meta">{{ lastRunTime(job.last_run) }}</span>
        </RouterLink>
        <span v-else>{{ t('common.notApplicable') }}</span>
      </td>
      <td>
        <RouterLink v-if="job.last_success_run" :to="runLink(job.last_success_run.run_id)">{{ lastRunTime(job.last_success_run) }}</RouterLink>
        <span v-else>{{ t('common.notApplicable') }}</span>
      </td>
      <td>{{ formatDate(job.next_due_at ?? job.next_due_times[0]) }}</td>
      <td>
        <div class="cron-status-stack">
          <template v-if="job.spec_error">
            <AppStatusBadge variant="error">{{ t('cron.specError') }}</AppStatusBadge>
            <span class="meta">{{ enumLabel('cron.reasons', job.spec_error) }}</span>
          </template>
          <template v-if="job.blocked">
            <AppStatusBadge variant="warning">{{ t('cron.blocked') }}</AppStatusBadge>
            <span v-if="job.block_reason" class="meta">{{ enumLabel('cron.reasons', job.block_reason) }}</span>
            <RouterLink v-if="job.blocking_run_id" :to="runLink(job.blocking_run_id)">
              {{ t('cron.blockingRun', { runId: job.blocking_run_id }) }}
            </RouterLink>
          </template>
          <AppStatusBadge v-if="!job.spec_error && !job.blocked" :variant="job.active ? 'success' : 'neutral'">
            {{ job.active ? t('cron.active') : t('cron.inactive') }}
          </AppStatusBadge>
          <template v-if="job.mapping_error">
            <AppStatusBadge variant="warning">{{ t('cron.mappingError') }}</AppStatusBadge>
            <span class="meta">{{ enumLabel('cron.reasons', job.mapping_error) }}</span>
          </template>
        </div>
      </td>
      <td class="cron-table-actions">
        <AppButton compact variant="secondary" @click="emit('launch', job.job_id)">{{ t('cron.runNow') }}</AppButton>
      </td>
    </tr>
  </AppTable>
  <AppTableEmpty v-else :message="t('cron.noJobs')" />
</template>
