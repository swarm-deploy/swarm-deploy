<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { ApiError } from "../../api/client";
import { fetchCronLaunchPreview, rerunCronRun, startCronRun, type CronLaunchPreview, type CronSpecSummary } from "../../api/cron";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppModal from "../common/AppModal.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import CronErrorNotice from "./CronErrorNotice.vue";
import { isServiceVersion, newConfirmationKey } from "./cronPresentation";

const props = defineProps<{
  jobID: string;
  rerunOf?: string;
  runLink: (id: string) => RouteLocationRaw;
  lastReconcile?: string;
}>();
const emit = defineEmits<{ close: []; launched: [runID: string] }>();

const visibleFields = [
  "image", "image_digest", "mode", "replicas", "restart_policy_condition", "update_failure_action",
  "schedule", "effective_tz", "rules_source", "output_fields", "env_count", "args_count",
  "mounts_count", "secrets_count", "configs_count",
] as const satisfies readonly (keyof CronSpecSummary)[];

const preview = ref<CronLaunchPreview>();
const loading = ref(false);
const submitting = ref(false);
const previewError = ref<unknown>();
const launchError = ref<unknown>();
const conflict = computed(() => launchError.value instanceof ApiError && launchError.value.status === 409
  ? launchError.value : undefined);
let key: string | undefined;

const title = computed(() => t(props.rerunOf ? "cron.rerun" : "cron.runNow"));
const usableVersion = computed(() => Boolean(preview.value?.service_id) && isServiceVersion(preview.value?.service_version));
const canConfirm = computed(() => preview.value?.can_start && usableVersion.value && !conflict.value && !loading.value && !submitting.value);

async function loadPreview() {
  if (loading.value || submitting.value) return;
  key = undefined;
  preview.value = undefined;
  launchError.value = undefined;
  previewError.value = undefined;
  loading.value = true;
  try {
    preview.value = await fetchCronLaunchPreview(props.jobID, props.rerunOf);
  } catch (error) {
    previewError.value = error;
  } finally {
    loading.value = false;
  }
}

function showValue(value: CronSpecSummary[typeof visibleFields[number]] | undefined) {
  if (Array.isArray(value)) return value.join(", ") || t("common.notApplicable");
  if (typeof value === "number") return formatNumber(value);
  return value || t("common.notApplicable");
}

async function confirm() {
  const snapshot = preview.value;
  if (!canConfirm.value || !snapshot || !isServiceVersion(snapshot.service_version)) return;
  submitting.value = true;
  launchError.value = undefined;
  const payload = { service_id: snapshot.service_id, service_version: snapshot.service_version };
  try {
    key ??= newConfirmationKey();
    const run = props.rerunOf
      ? await rerunCronRun(props.rerunOf, payload, key)
      : await startCronRun(props.jobID, payload, key);
    emit("launched", run.run_id);
  } catch (error) {
    launchError.value = error;
  } finally {
    submitting.value = false;
  }
}

onMounted(loadPreview);
</script>

<template>
  <AppModal
    open as="form" labelledby="cron-launch-title" card-class="cron-modal-card"
    :busy="loading || submitting" :close-disabled="submitting" @close="emit('close')" @submit.prevent="confirm"
  >
    <template #title><h2 id="cron-launch-title">{{ title }}</h2></template>
    <div class="modal-body">
      <p v-if="loading" role="status">{{ t('cron.loadingPreview') }}</p>
      <CronErrorNotice v-else-if="previewError" :error="previewError" :retry="loadPreview" :last-reconcile="lastReconcile" :run-link="runLink" />
      <template v-else-if="preview">
        <p v-if="rerunOf && !preview.original" class="meta">
          {{ t('cron.originalUnavailable') }}
          <span v-if="preview.original_unavailable_reason">{{ enumLabel('cron.reasons', preview.original_unavailable_reason) }}</span>
        </p>
        <p v-if="rerunOf && preview.comparison_scope === 'visible_fields_only'" class="meta">{{ t('cron.visibleFieldsOnly') }}</p>
        <p class="meta">{{ t('cron.previewNextDue', { time: formatDate(preview.next_due_at) }) }}</p>
        <AppTable v-if="preview.current || preview.original" :aria-label="t('cron.launchPreview')" table-class="cron-table">
          <template #head>
            <tr>
              <th scope="col">{{ t('cron.field') }}</th>
              <th v-if="rerunOf && preview.original" scope="col">{{ t('cron.original') }}</th>
              <th scope="col">{{ t('cron.current') }}</th>
            </tr>
          </template>
          <tr v-for="field in visibleFields" :key="field" :class="{ 'cron-changed': Object.hasOwn(preview.changed_fields, field) }">
            <th scope="row">
              {{ t(`cron.previewFields.${field}`) }}
              <AppStatusBadge v-if="Object.hasOwn(preview.changed_fields, field)" variant="info">{{ t('cron.changed') }}</AppStatusBadge>
            </th>
            <td v-if="rerunOf && preview.original">{{ showValue(preview.original[field]) }}</td>
            <td>{{ showValue(preview.current?.[field]) }}</td>
          </tr>
        </AppTable>
        <div v-if="!preview.can_start" class="cron-notice" role="alert">
          <strong>{{ t('cron.launchBlocked') }}</strong>
          <span v-if="preview.block_reason">{{ enumLabel('cron.reasons', preview.block_reason) }}</span>
          <RouterLink v-if="preview.blocking_run_id" :to="runLink(preview.blocking_run_id)" @click="emit('close')">
            {{ t('cron.blockingRun', { runId: preview.blocking_run_id }) }}
          </RouterLink>
          <AppButton compact variant="secondary" @click="loadPreview">{{ t('cron.refreshPreview') }}</AppButton>
        </div>
        <div v-else-if="!usableVersion" class="cron-notice" role="alert">{{ t('cron.versionUnavailable') }}</div>
      </template>
      <div v-if="conflict" class="cron-notice" role="alert">
        <strong>{{ t('cron.stalePreview') }}</strong>
        <span v-if="conflict.reason">{{ enumLabel('cron.reasons', conflict.reason) }}</span>
        <RouterLink v-if="conflict.blockingRunID" :to="runLink(conflict.blockingRunID)" @click="emit('close')">
          {{ t('cron.blockingRun', { runId: conflict.blockingRunID }) }}
        </RouterLink>
        <AppButton compact variant="secondary" @click="loadPreview">{{ t('cron.refreshPreview') }}</AppButton>
      </div>
      <CronErrorNotice v-else-if="launchError" :error="launchError" :last-reconcile="lastReconcile" :run-link="runLink" />
      <div class="cron-actions">
        <AppButton compact variant="secondary" :disabled="submitting" @click="emit('close')">{{ t('common.cancel') }}</AppButton>
        <AppButton type="submit" compact :disabled="!canConfirm">{{ submitting ? t('cron.submitting') : title }}</AppButton>
      </div>
    </div>
  </AppModal>
</template>
