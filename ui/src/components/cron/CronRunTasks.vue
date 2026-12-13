<script setup lang="ts">
import { ref } from "vue";
import type { CronRunTask } from "../../api/cron";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppCopyButton from "../common/AppCopyButton.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronTaskLogs from "./CronTaskLogs.vue";
import { executionDuration, statusVariant } from "./cronPresentation";

defineProps<{ runID: string; tasks: CronRunTask[]; lastReconcile?: string }>();
const logTask = ref<string>();
</script>

<template>
  <AppTableEmpty v-if="!tasks.length" :message="t('cron.noTasks')" />
  <section v-for="task in tasks" :key="task.task_id" class="cron-task cron-content">
    <div class="cron-actions">
      <strong>{{ t('cron.taskLabel', { taskId: task.task_id }) }}</strong>
      <AppCopyButton :value="task.task_id" :label="t('cron.copyTaskID')" />
      <AppButton
        compact variant="secondary" :aria-expanded="logTask === task.task_id"
        @click="logTask = logTask === task.task_id ? undefined : task.task_id"
      >{{ logTask === task.task_id ? t('cron.hideLogs') : t('cron.loadLogs') }}</AppButton>
    </div>
    <dl class="cron-metadata">
      <div><dt>{{ t('cron.slot') }}</dt><dd>{{ formatNumber(task.slot) }}</dd></div>
      <div><dt>{{ t('cron.state') }}</dt><dd>{{ enumLabel('cron.taskStates', task.state, t('common.notApplicable')) }}</dd></div>
      <div><dt>{{ t('cron.desiredState') }}</dt><dd>{{ enumLabel('cron.taskStates', task.desired_state, t('common.notApplicable')) }}</dd></div>
      <div><dt>{{ t('cron.startedAt') }}</dt><dd>{{ formatDate(task.started_at) }}</dd></div>
      <div><dt>{{ t('cron.finishedAt') }}</dt><dd>{{ formatDate(task.finished_at) }}</dd></div>
      <div><dt>{{ t('common.duration') }}</dt><dd>{{ executionDuration(task.started_at, task.finished_at) }}</dd></div>
      <div><dt>{{ t('common.image') }}</dt><dd>{{ task.image || t('common.notApplicable') }}</dd></div>
      <div><dt>{{ t('cron.previewFields.image_digest') }}</dt><dd>{{ task.image_digest || t('common.notApplicable') }}</dd></div>
      <div><dt>{{ t('cron.node') }}</dt><dd>{{ task.node_id || t('common.notApplicable') }}</dd></div>
      <div><dt>{{ t('cron.platform') }}</dt><dd>{{ [task.node_os, task.node_arch].filter(Boolean).join('/') || t('common.notApplicable') }}</dd></div>
      <div><dt>{{ t('cron.exitCode') }}</dt><dd>{{ task.exit_code ?? t('common.notApplicable') }}</dd></div>
      <div>
        <dt>{{ t('cron.collectionStatus') }}</dt>
        <dd>
          <AppStatusBadge :variant="statusVariant(task.collection_status)">
            {{ enumLabel('cron.collection', task.collection_status, t('common.notApplicable')) }}
          </AppStatusBadge>
          <span v-if="task.collection_reason"> {{ enumLabel('cron.reasons', task.collection_reason) }}</span>
        </dd>
      </div>
      <div v-if="task.error_message"><dt>{{ t('cron.reason') }}</dt><dd>{{ enumLabel('cron.reasons', task.error_message) }}</dd></div>
    </dl>
    <CronTaskLogs v-if="logTask === task.task_id" :runID="runID" :taskID="task.task_id" :last-reconcile="lastReconcile" />
  </section>
</template>

<style scoped>
.cron-task {
  min-width: 0;
  overflow-wrap: anywhere;
}
.cron-task + .cron-task {
  border-top: 1px solid var(--border-subtle);
  padding-top: 10px;
}
</style>
