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

function taskStateVariant(state?: string) {
  switch (state) {
    case "complete": return "success";
    case "failed":
    case "rejected": return "error";
    case "running":
    case "starting": return "info";
    case "orphaned":
    case "shutdown": return "warning";
    default: return "neutral";
  }
}
</script>

<template>
  <AppTableEmpty v-if="!tasks.length" :message="t('cron.noTasks')" />
  <section v-for="task in tasks" :key="task.task_id" class="cron-task cron-content">
    <div class="cron-log-toolbar">
      <div class="cron-actions">
        <strong>{{ t('cron.taskLabel', { taskId: task.task_id }) }}</strong>
        <AppCopyButton :value="task.task_id" :label="t('cron.copyTaskID')" />
        <AppStatusBadge v-if="task.state" :variant="taskStateVariant(task.state)">
          {{ enumLabel('cron.taskStates', task.state) }}
        </AppStatusBadge>
        <span v-if="task.exit_code !== undefined" class="meta">{{ t('cron.exitCode') }}: {{ task.exit_code }}</span>
      </div>
      <AppButton
        compact variant="secondary" :aria-expanded="logTask === task.task_id"
        @click="logTask = logTask === task.task_id ? undefined : task.task_id"
      >{{ logTask === task.task_id ? t('cron.hideLogs') : t('cron.loadLogs') }}</AppButton>
    </div>
    <dl class="cron-metadata">
      <div><dt>{{ t('cron.startedAt') }}</dt><dd>{{ formatDate(task.started_at) }}</dd></div>
      <div><dt>{{ t('cron.finishedAt') }}</dt><dd>{{ formatDate(task.finished_at) }}</dd></div>
      <div><dt>{{ t('common.duration') }}</dt><dd>{{ executionDuration(task.started_at, task.finished_at) }}</dd></div>
      <div><dt>{{ t('common.image') }}</dt><dd><code>{{ task.image || t('common.notApplicable') }}</code></dd></div>
      <div><dt>{{ t('cron.node') }}</dt><dd>{{ task.node_id || t('common.notApplicable') }}</dd></div>
      <div v-if="task.collection_status && task.collection_status !== 'disabled'">
        <dt>{{ t('cron.collectionStatus') }}</dt>
        <dd>
          <AppStatusBadge :variant="statusVariant(task.collection_status)">
            {{ enumLabel('cron.collection', task.collection_status) }}
          </AppStatusBadge>
          <span v-if="task.collection_reason" class="meta">{{ enumLabel('cron.reasons', task.collection_reason) }}</span>
        </dd>
      </div>
      <div v-if="task.error_message"><dt>{{ t('cron.reason') }}</dt><dd>{{ enumLabel('cron.reasons', task.error_message) }}</dd></div>
    </dl>
    <details class="cron-details-disclosure">
      <summary>{{ t('cron.technicalDetails') }}</summary>
      <dl class="cron-metadata">
        <div><dt>{{ t('cron.slot') }}</dt><dd>{{ formatNumber(task.slot) }}</dd></div>
        <div><dt>{{ t('cron.desiredState') }}</dt><dd>{{ enumLabel('cron.taskStates', task.desired_state, t('common.notApplicable')) }}</dd></div>
        <div><dt>{{ t('cron.platform') }}</dt><dd>{{ [task.node_os, task.node_arch].filter(Boolean).join('/') || t('common.notApplicable') }}</dd></div>
        <div><dt>{{ t('cron.previewFields.image_digest') }}</dt><dd><code class="cron-id-row">{{ task.image_digest || t('common.notApplicable') }}</code></dd></div>
      </dl>
    </details>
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
