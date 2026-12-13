<script setup lang="ts">
import type { CronRunTask } from "../../api/cron";
import { t } from "../../i18n";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronTaskLogs from "./CronTaskLogs.vue";

defineProps<{ runID: string; tasks: CronRunTask[]; lastReconcile?: string }>();
</script>

<template>
  <AppTableEmpty v-if="!tasks.length" :message="t('cron.noTasks')" />
  <CronTaskLogs v-for="task in tasks" :key="task.task_id" :runID="runID" :taskID="task.task_id" :last-reconcile="lastReconcile" />
</template>
