<script setup lang="ts">
import type { CronCoverage, CronJob, CronRun, CronScheduleGap } from "../../api/cron";
import type { RouteLocationRaw } from "vue-router";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import { executionDuration, runActor, runStatus, statusVariant } from "./cronPresentation";

defineProps<{
  runs: CronRun[];
  gaps: CronScheduleGap[];
  coverage?: CronCoverage;
  jobs: Map<string, CronJob>;
  runLink: (id: string, artifacts?: boolean) => RouteLocationRaw;
}>();

function hasCoverageWarning(coverage: CronCoverage) {
  return coverage.incomplete_observations || coverage.unmapped_jobs || coverage.pending_collections || coverage.last_incomplete_at;
}

function mutedCollection(status: string) {
  return status === "disabled" || status === "not_started";
}
</script>

<template>
  <div v-if="coverage && hasCoverageWarning(coverage)" class="cron-banner" role="status">
    <strong>{{ t('cron.incompleteCoverage') }}</strong>
    <div class="cron-banner-items">
      <span v-if="coverage.incomplete_observations">{{ t('cron.incompleteObservations', { count: formatNumber(coverage.incomplete_observations) }) }}</span>
      <span v-if="coverage.unmapped_jobs">{{ t('cron.unmappedJobs', { count: formatNumber(coverage.unmapped_jobs) }) }}</span>
      <span v-if="coverage.pending_collections">{{ t('cron.pendingCollections', { count: formatNumber(coverage.pending_collections) }) }}</span>
      <span v-if="coverage.last_incomplete_at">{{ t('cron.lastIncomplete', { time: formatDate(coverage.last_incomplete_at) }) }}</span>
    </div>
  </div>

  <div v-if="gaps.length" class="cron-banner" role="status">
    <strong>{{ t('cron.scheduleGaps') }}</strong>
    <ul class="cron-gap-list">
      <li v-for="(gap, index) in gaps" :key="index">
        {{ jobs.get(gap.job_id)?.service_name || gap.job_id }} ·
        {{ t('cron.gapRange', { from: gap.from ?? t('common.notApplicable'), to: gap.to ?? t('common.notApplicable') }) }} ·
        {{ gap.count === undefined ? t('cron.gapCountUnknown') : t('cron.gapCount', { count: formatNumber(gap.count) }) }}
        <span v-if="gap.reason"> · {{ enumLabel('cron.reasons', gap.reason) }}</span>
      </li>
    </ul>
  </div>

  <AppTable v-if="runs.length" :aria-label="t('cron.runs')" min-width="680px" table-class="cron-table">
    <template #head>
      <tr>
        <th scope="col">{{ t('common.time') }}</th>
        <th scope="col">{{ t('cron.jobService') }}</th>
        <th scope="col">{{ t('cron.source') }}</th>
        <th scope="col">{{ t('common.status') }}</th>
        <th scope="col">{{ t('common.duration') }}</th>
        <th scope="col">{{ t('cron.artifacts') }}</th>
      </tr>
    </template>
    <tr v-for="run in runs" :key="run.run_id">
      <td><time :datetime="run.created_at">{{ formatDate(run.created_at) }}</time></td>
      <td>
        <RouterLink :to="runLink(run.run_id)" :title="t('cron.runID', { runId: run.run_id })">
          {{ jobs.get(run.job_id)?.service_name || run.job_id }}
        </RouterLink>
        <span v-if="jobs.get(run.job_id)?.stack_name" class="meta">{{ jobs.get(run.job_id)?.stack_name }}</span>
      </td>
      <td>
        <div class="cron-cell-stack">
          <span>{{ enumLabel('cron.sources', run.trigger_source) }}</span>
          <span v-if="runActor(run)" class="meta">{{ runActor(run) }}</span>
        </div>
      </td>
      <td>
        <div class="cron-status-stack">
          <AppStatusBadge :variant="statusVariant(run.status)">{{ runStatus(run.status) }}</AppStatusBadge>
          <span v-if="run.reason" class="meta">{{ enumLabel('cron.reasons', run.reason) }}</span>
        </div>
      </td>
      <td>{{ executionDuration(run.started_at, run.finished_at) }}</td>
      <td>
        <RouterLink
          :to="runLink(run.run_id, true)"
          :aria-label="t('cron.openArtifacts', { runId: run.run_id })"
          :class="{ 'cron-collection-muted': mutedCollection(run.collection_status) }"
        >
          <AppStatusBadge :variant="statusVariant(run.collection_status)">
            {{ enumLabel('cron.collection', run.collection_status, t('common.notApplicable')) }}
          </AppStatusBadge>
        </RouterLink>
      </td>
    </tr>
  </AppTable>
  <AppTableEmpty v-else :message="t('cron.noRuns')" />
</template>
