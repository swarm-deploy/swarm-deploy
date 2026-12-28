<script setup lang="ts">
import { AppNotice } from "@swarm-deploy/uikit/source";
import { computed } from "vue";
import { ApiError } from "../../api/client";
import { enumLabel, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";

const props = defineProps<{
  error: unknown;
  lastReconcile?: string;
  retry?: () => void;
  openHistory?: () => void;
}>();

const apiError = computed(() => props.error instanceof ApiError ? props.error : undefined);
const message = computed(() => {
  switch (apiError.value?.code) {
    case "cron_disabled": return t("cron.disabled");
    case "cron_unavailable": return t("cron.unavailable");
    case "not_found": return t("cron.notFound");
    case "conflict":
    case "unprocessable_entity": return t("cron.launchBlocked");
    default: return t("common.requestFailed");
  }
});
</script>

<template>
  <AppNotice role="alert">
    <strong>{{ message }}</strong>
    <span v-if="apiError?.code === 'cron_unavailable' && lastReconcile">
      {{ t('cron.lastReconcile', { time: formatDate(lastReconcile) }) }}
    </span>
    <span v-if="apiError?.reason">{{ enumLabel('cron.reasons', apiError.reason.toLowerCase()) }}</span>
    <span v-else-if="apiError && !['cron_disabled', 'cron_unavailable', 'not_found', 'conflict', 'unprocessable_entity'].includes(apiError.code ?? '')">
      {{ apiError.message }}
    </span>
    <template v-if="apiError?.blockingRunID">
      <span>{{ t('cron.blockingRun', { runId: apiError.blockingRunID }) }}</span>
      <button v-if="openHistory" type="button" class="app-notice-link" @click="openHistory()">{{ t('cron.historyLink') }}</button>
    </template>
    <AppButton v-if="retry && apiError?.code !== 'cron_disabled' && apiError?.code !== 'not_found'" compact variant="secondary" @click="retry">
      {{ t('common.retry') }}
    </AppButton>
  </AppNotice>
</template>
