<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { ApiError } from "../../api/client";
import { resolveCronRun, type CronRunDetails } from "../../api/cron";
import { formatNumber, t } from "../../i18n";
import AppButton from "../common/AppButton.vue";
import AppModal from "../common/AppModal.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import CronErrorNotice from "./CronErrorNotice.vue";
import { isServiceVersion, newConfirmationKey } from "./cronPresentation";

const props = defineProps<{ runID: string; details: CronRunDetails }>();
const emit = defineEmits<{ close: []; resolved: []; refresh: [] }>();
const reason = ref("");
const submitting = ref(false);
const error = ref<unknown>();
let key: string | undefined;

const conflict = computed(() => error.value instanceof ApiError && error.value.status === 409);
const targetAvailable = computed(() => Boolean(props.details.current_service_id) && (
  props.details.service_removed || isServiceVersion(props.details.current_service_version)
));
const canConfirm = computed(() => targetAvailable.value && reason.value.trim() && !submitting.value && !conflict.value);

watch(() => reason.value.trim(), () => { key = undefined; }, { flush: "sync" });

async function confirm() {
  if (!canConfirm.value) return;
  const details = props.details;
  submitting.value = true;
  error.value = undefined;
  try {
    key ??= newConfirmationKey();
    await resolveCronRun(props.runID, {
      service_id: details.current_service_id,
      service_version: details.service_removed ? undefined : details.current_service_version,
      service_removed: details.service_removed,
      reason: reason.value.trim(),
    }, key);
    emit("resolved");
  } catch (failure) {
    error.value = failure;
  } finally {
    submitting.value = false;
  }
}
</script>

<template>
  <AppModal
    open as="form" labelledby="cron-resolve-title" :busy="submitting" :close-disabled="submitting"
    @close="emit('close')" @submit.prevent="confirm"
  >
    <template #title><h2 id="cron-resolve-title">{{ t('cron.resolveLock') }}</h2></template>
    <div class="modal-body">
      <dl class="cron-metadata">
        <div><dt>{{ t('cron.serviceID') }}</dt><dd>{{ details.current_service_id || t('common.notApplicable') }}</dd></div>
        <div>
          <dt>{{ t('cron.serviceVersion') }}</dt>
          <dd>
            <AppStatusBadge v-if="details.service_removed" variant="warning">{{ t('cron.serviceRemoved') }}</AppStatusBadge>
            <span v-else>{{ details.current_service_version === undefined ? t('common.notApplicable') : formatNumber(details.current_service_version) }}</span>
          </dd>
        </div>
      </dl>
      <label class="events-filter-field cron-field">
        {{ t('cron.resolveReason') }}
        <textarea v-model="reason" rows="3" required :disabled="submitting" />
      </label>
      <div v-if="!targetAvailable" class="cron-notice" role="alert">{{ t('cron.versionUnavailable') }}</div>
      <CronErrorNotice v-if="error" :error="error" :last-reconcile="details.last_reconcile_at" />
      <div class="cron-actions">
        <AppButton compact variant="secondary" :disabled="submitting" @click="emit('close')">{{ t('common.cancel') }}</AppButton>
        <AppButton v-if="conflict" compact variant="secondary" @click="emit('refresh')">{{ t('cron.refreshRun') }}</AppButton>
        <AppButton v-else type="submit" compact variant="danger" :disabled="!canConfirm">
          {{ submitting ? t('cron.submitting') : t('cron.resolveLock') }}
        </AppButton>
      </div>
    </div>
  </AppModal>
</template>
