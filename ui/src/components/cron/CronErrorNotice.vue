<script setup lang="ts">
import { computed } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { ApiError } from "../../api/client";
import { enumLabel, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";

const props = defineProps<{
  error: unknown;
  lastReconcile?: string;
  retry?: () => void;
  runLink?: (runID: string) => RouteLocationRaw;
}>();

const apiError = computed(() => props.error instanceof ApiError ? props.error : undefined);
const message = computed(() => {
  switch (apiError.value?.code) {
    case "cron_disabled": return t("cron.disabled");
    case "cron_unavailable": return t("cron.unavailable");
    case "not_found": return t("cron.notFound");
    case "launch_blocked": return t("cron.launchBlocked");
    case "version_unavailable": return t("cron.versionUnavailable");
    default: return t("common.requestFailed");
  }
});
</script>

<template>
  <div class="cron-notice" role="alert">
    <strong>{{ message }}</strong>
    <span v-if="apiError?.code === 'cron_unavailable' && lastReconcile">
      {{ t('cron.lastReconcile', { time: formatDate(lastReconcile) }) }}
    </span>
    <span v-if="apiError?.reason">{{ enumLabel('cron.reasons', apiError.reason) }}</span>
    <span v-else-if="apiError && !['cron_disabled', 'cron_unavailable', 'not_found', 'launch_blocked', 'version_unavailable'].includes(apiError.code ?? '')">
      {{ apiError.message }}
    </span>
    <RouterLink v-if="apiError?.blockingRunID && runLink" :to="runLink(apiError.blockingRunID)">
      {{ t('cron.runID', { runId: apiError.blockingRunID }) }}
    </RouterLink>
    <AppButton v-if="retry && apiError?.code !== 'cron_disabled' && apiError?.code !== 'not_found'" compact variant="secondary" @click="retry">
      {{ t('common.retry') }}
    </AppButton>
  </div>
</template>
