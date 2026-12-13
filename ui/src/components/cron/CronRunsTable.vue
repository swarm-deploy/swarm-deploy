<script setup lang="ts">
import type { CronJob, CronRun, CronScheduleGap } from "../../api/cron";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import { executionDuration, runActor, runStatus, statusVariant } from "./cronPresentation";

defineProps<{
  runs: CronRun[];
  gaps: CronScheduleGap[];
  jobs: Map<string, CronJob>;
}>();
const emit = defineEmits<{ open: [id: string] }>();

</script>

<template>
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

  <AppTable v-if="runs.length" :aria-label="t('cron.runs')" min-width="680px" table-class="cron-table cron-responsive-table">
    <template #head>
      <tr>
        <th class="cron-desktop-cell" scope="col">{{ t('common.time') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('common.service') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('cron.source') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('common.status') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('common.duration') }}</th>
        <th class="cron-mobile-cell" scope="col">{{ t('cron.runs') }}</th>
      </tr>
    </template>
    <tr v-for="run in runs" :key="run.run_id" class="app-table-row--clickable" tabindex="0" role="button"
      :aria-label="t('cron.runID', { runId: run.run_id })"
      @click="emit('open', run.run_id)" @keydown.enter="emit('open', run.run_id)" @keydown.space.prevent="emit('open', run.run_id)">
      <td class="cron-desktop-cell"><time :datetime="run.created_at">{{ formatDate(run.created_at) }}</time></td>
      <td class="cron-desktop-cell">
        {{ jobs.get(run.job_id)?.service_name || run.job_id }}
        <span v-if="jobs.get(run.job_id)?.stack_name" class="meta">{{ jobs.get(run.job_id)?.stack_name }}</span>
      </td>
      <td class="cron-desktop-cell">
        <div class="cron-cell-stack">
          <span>{{ enumLabel('cron.sources', run.trigger_source) }}</span>
          <span v-if="runActor(run)" class="meta">{{ runActor(run) }}</span>
        </div>
      </td>
      <td class="cron-desktop-cell">
        <div class="cron-status-stack">
          <AppStatusBadge :variant="statusVariant(run.status)">{{ runStatus(run.status) }}</AppStatusBadge>
          <span v-if="run.reason" class="meta">{{ enumLabel('cron.reasons', run.reason) }}</span>
        </div>
      </td>
      <td class="cron-desktop-cell">{{ executionDuration(run.started_at, run.finished_at) }}</td>
      <td class="cron-mobile-cell">
        <div class="cron-mobile-summary">
          <div class="cron-mobile-heading">
            <strong>{{ jobs.get(run.job_id)?.service_name || run.job_id }}</strong>
            <span v-if="jobs.get(run.job_id)?.stack_name">{{ jobs.get(run.job_id)?.stack_name }}</span>
          </div>
          <time :datetime="run.created_at">{{ formatDate(run.created_at) }}</time>
          <dl class="cron-mobile-details">
            <div><dt>{{ t('cron.source') }}:</dt><dd>{{ enumLabel('cron.sources', run.trigger_source) }}<template v-if="runActor(run)"> · {{ runActor(run) }}</template></dd></div>
            <div><dt>{{ t('common.status') }}:</dt><dd><AppStatusBadge :variant="statusVariant(run.status)">{{ runStatus(run.status) }}</AppStatusBadge><template v-if="run.reason"> · {{ enumLabel('cron.reasons', run.reason) }}</template></dd></div>
            <div><dt>{{ t('common.duration') }}:</dt><dd>{{ executionDuration(run.started_at, run.finished_at) }}</dd></div>
          </dl>
        </div>
      </td>
    </tr>
  </AppTable>
  <AppTableEmpty v-else :message="t('cron.noRuns')" />
</template>
