<script setup lang="ts">
import { ref, watch } from "vue";
import type { CronRunSummary, CronScheduleGap } from "../../api/cron";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronRunArtifacts from "./CronRunArtifacts.vue";
import { executionDuration, runActor, runStatus, statusVariant } from "./cronPresentation";

const props = defineProps<{
  runs: CronRunSummary[];
  gaps: CronScheduleGap[];
  initialRunID?: string;
}>();
const expandedRunID = ref<string>();

watch(() => props.initialRunID, (id) => { expandedRunID.value = id; }, { immediate: true });

function runTime(run: CronRunSummary) {
  return run.scheduled_at ?? run.created_at;
}

function toggleArtifacts(runID: string) {
  expandedRunID.value = expandedRunID.value === runID ? undefined : runID;
}

</script>

<template>
  <p v-if="runs.length && initialRunID && !runs.some(run => run.run_id === initialRunID)" class="meta" role="status">
    {{ t('cron.runNotOnPage') }}
  </p>
  <div v-if="gaps.length" class="cron-banner" role="status">
    <strong>{{ t('cron.scheduleGaps') }}</strong>
    <ul class="cron-gap-list">
      <li v-for="(gap, index) in gaps" :key="index">
        {{ t('cron.gapRange', { from: gap.from ?? t('common.notApplicable'), to: gap.to ?? t('common.notApplicable') }) }} ·
        {{ gap.count === undefined ? t('cron.gapCountUnknown') : t('cron.gapCount', { count: formatNumber(gap.count) }) }}
        <span v-if="gap.reason"> · {{ enumLabel('cron.reasons', gap.reason) }}</span>
      </li>
    </ul>
  </div>

  <AppTable v-if="runs.length" :aria-label="t('cron.runs')" min-width="420px" table-class="cron-table cron-responsive-table">
    <template #head>
      <tr>
        <th class="cron-desktop-cell" scope="col">{{ t('common.time') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('cron.source') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('common.status') }}</th>
        <th class="cron-desktop-cell" scope="col">{{ t('common.duration') }}</th>
        <th class="cron-mobile-cell" colspan="4" scope="col">{{ t('cron.runs') }}</th>
      </tr>
    </template>
    <template v-for="run in runs" :key="run.run_id">
      <tr class="app-table-row--clickable cron-run-row" @click="toggleArtifacts(run.run_id)">
        <td class="cron-desktop-cell">
          <button
            type="button" class="cron-run-time" :aria-expanded="expandedRunID === run.run_id"
            :aria-label="t('cron.artifactsForRun', { runId: run.run_id })"
          >
            <time :datetime="runTime(run)">{{ formatDate(runTime(run)) }}</time>
          </button>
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
        <td class="cron-mobile-cell" colspan="4">
          <div class="cron-mobile-summary">
            <button
              type="button" class="cron-run-time" :aria-expanded="expandedRunID === run.run_id"
              :aria-label="t('cron.artifactsForRun', { runId: run.run_id })"
            >
              <time :datetime="runTime(run)">{{ formatDate(runTime(run)) }}</time>
            </button>
            <dl class="cron-mobile-details">
              <div><dt>{{ t('common.status') }}:</dt><dd><AppStatusBadge :variant="statusVariant(run.status)">{{ runStatus(run.status) }}</AppStatusBadge><template v-if="run.reason"> · {{ enumLabel('cron.reasons', run.reason) }}</template></dd></div>
              <div><dt>{{ t('common.duration') }}:</dt><dd>{{ executionDuration(run.started_at, run.finished_at) }}</dd></div>
            </dl>
          </div>
        </td>
      </tr>
      <tr v-if="expandedRunID === run.run_id" class="cron-artifacts-row">
        <td colspan="4">
          <CronRunArtifacts :key="run.run_id" :runID="run.run_id" :initial-artifacts="run.artifacts" :initial-cursor="run.artifacts_next_cursor" />
        </td>
      </tr>
    </template>
  </AppTable>
  <AppTableEmpty v-else :message="t('cron.noRuns')" />
</template>
