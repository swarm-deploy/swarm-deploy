<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useRouter, type RouteLocationRaw } from "vue-router";
import { ApiError } from "../../api/client";
import { fetchCronRun, type CronJob, type CronRunDetails } from "../../api/cron";
import { enumLabel, t } from "../../i18n";
import { openNewAssistantChat } from "../../router/assistant";
import { useAssistantStore } from "../../stores/assistant";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppCopyButton from "../common/AppCopyButton.vue";
import AppDrawer from "../common/AppDrawer.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import AppTabs from "../common/AppTabs.vue";
import CronErrorNotice from "./CronErrorNotice.vue";
import CronResolveModal from "./CronResolveModal.vue";
import CronRunArtifacts from "./CronRunArtifacts.vue";
import CronRunTasks from "./CronRunTasks.vue";
import { executionDuration, runActor, runStatus, statusVariant } from "./cronPresentation";

const props = defineProps<{
  runID: string;
  jobs: Map<string, CronJob>;
  showArtifacts: boolean;
  runLink: (id: string) => RouteLocationRaw;
  lastReconcile?: string;
}>();
const emit = defineEmits<{
  close: [];
  launch: [jobID: string, rerunOf?: string];
  reconciled: [timestamp?: string];
  resolved: [];
}>();

const router = useRouter();
const assistantStore = useAssistantStore();
const details = ref<CronRunDetails>();
const run = computed(() => details.value?.run);
const job = computed(() => run.value ? props.jobs.get(run.value.job_id) : undefined);
const loading = ref(false);
const error = ref<unknown>();
const resolveOpen = ref(false);
const activeTab = ref(props.showArtifacts ? "artifacts" : "status");
const tabs = computed(() => [
  { value: "status", label: t("common.status"), id: "cron-run-status-tab", panelId: "cron-run-status-panel" },
  { value: "artifacts", label: t("cron.artifacts"), id: "cron-run-artifacts-tab", panelId: "cron-run-artifacts-panel" },
  { value: "logs", label: t("cron.logs"), id: "cron-run-logs-tab", panelId: "cron-run-logs-panel" },
]);
const artifactsHeading = ref<HTMLElement>();

async function load() {
  resolveOpen.value = false;
  loading.value = true;
  details.value = undefined;
  error.value = undefined;
  try {
    const result = await fetchCronRun(props.runID);
    emit("reconciled", result.last_reconcile_at);
    if (!result.run) throw new ApiError(t("cron.notFound"), 404, { error_code: "not_found" });
    details.value = result;
  } catch (failure) {
    error.value = failure;
  } finally {
    loading.value = false;
  }
}

async function askAssistant() {
  if (!await openNewAssistantChat(router)) return;
  assistantStore.prefilledPrompt = t("cron.askAssistantPrompt", { runId: props.runID });
  emit("close");
}

function resolved() {
  emit("resolved");
  void load();
}

watch([() => props.showArtifacts, artifactsHeading], ([show, heading]) => {
  if (!show || !heading) return;
  heading.focus({ preventScroll: true });
  heading.scrollIntoView?.({ block: "start" });
}, { flush: "post" });
watch(() => props.showArtifacts, (show) => {
  if (show) activeTab.value = "artifacts";
});

onMounted(load);
</script>

<template>
  <AppDrawer open labelledby="cron-run-title" panel-class="cron-drawer-panel" :busy="loading" @close="emit('close')">
    <template #title>
      <div class="cron-actions">
        <h2 id="cron-run-title">{{ job?.service_name || run?.job_id || t('cron.runID', { runId: runID }) }}</h2>
        <AppStatusBadge v-if="run" :variant="statusVariant(run.status)">{{ runStatus(run.status) }}</AppStatusBadge>
      </div>
      <div class="meta cron-actions">
        <span v-if="job?.stack_name">{{ job.stack_name }} ·</span>
        <span class="cron-id-row">
          {{ t('cron.runID', { runId: runID }) }}
          <AppCopyButton :value="runID" :label="t('cron.copyRunID')" />
        </span>
        <template v-if="run">
          <span>· {{ enumLabel('cron.sources', run.trigger_source) }}</span>
          <span v-if="runActor(run)">({{ runActor(run) }})</span>
        </template>
      </div>
    </template>

    <div class="cron-content cron-drawer-body">
      <AppTableEmpty v-if="loading" role="status" :message="t('common.loading')" />
      <CronErrorNotice v-else-if="error" :error="error" :retry="load" :last-reconcile="lastReconcile" :run-link="runLink" />
      <template v-else-if="details && run">
        <AppTabs v-model="activeTab" class="cron-drawer-tabs" :tabs="tabs" :label="t('cron.runSections')" density="compact" />
        <div v-show="activeTab === 'status'" id="cron-run-status-panel" class="cron-content" role="tabpanel" aria-labelledby="cron-run-status-tab">
        <div v-if="details.original_run || run.rerun_of || details.reruns.length" class="cron-actions">
          <RouterLink v-if="details.original_run || run.rerun_of" :to="runLink(details.original_run?.run_id || run.rerun_of)">
            {{ t('cron.originalRun', { runId: details.original_run?.run_id || run.rerun_of }) }}
          </RouterLink>
          <span v-if="details.reruns.length" class="meta">{{ t('cron.reruns') }}:</span>
          <RouterLink v-for="rerun in details.reruns" :key="rerun.run_id" :to="runLink(rerun.run_id)">
            {{ t('cron.runID', { runId: rerun.run_id }) }}
          </RouterLink>
        </div>

          <div v-if="run.reason" class="cron-notice" role="status">
            <strong>{{ enumLabel('cron.reasons', run.reason) }}</strong>
          </div>
          <dl class="cron-metadata">
            <div><dt>{{ t('cron.source') }}</dt><dd>{{ enumLabel('cron.sources', run.trigger_source) }}<template v-if="runActor(run)"> · {{ runActor(run) }}</template></dd></div>
            <div><dt>{{ t('cron.startedAt') }}</dt><dd>{{ formatDate(run.started_at) }}</dd></div>
            <div><dt>{{ t('cron.finishedAt') }}</dt><dd>{{ formatDate(run.finished_at) }}</dd></div>
            <div><dt>{{ t('common.duration') }}</dt><dd>{{ executionDuration(run.started_at, run.finished_at) }}</dd></div>
            <div><dt>{{ t('cron.jobID') }}</dt><dd><code class="cron-id-row">{{ run.job_id }}</code></dd></div>
            <div><dt>{{ t('cron.serviceID') }}</dt><dd><code class="cron-id-row">{{ run.service_id || t('common.notApplicable') }}</code></dd></div>
          </dl>
          <div v-if="details.slot_held || run.blocking_run_id" class="cron-actions">
            <AppStatusBadge v-if="details.slot_held" variant="warning">{{ t('cron.slotHeld') }}</AppStatusBadge>
            <RouterLink v-if="run.blocking_run_id" :to="runLink(run.blocking_run_id)">
              {{ t('cron.blockingRun', { runId: run.blocking_run_id }) }}
            </RouterLink>
          </div>
          <p v-if="details.slot_held && !details.can_resolve" class="cron-notice" role="status">
            <strong>{{ t('cron.resolveBlocked') }}</strong>
            <span v-if="details.resolve_block_reason">{{ enumLabel('cron.reasons', details.resolve_block_reason) }}</span>
          </p>
        </div>

        <div v-show="activeTab === 'artifacts'" id="cron-run-artifacts-panel" ref="artifactsHeading" class="cron-content" role="tabpanel" aria-labelledby="cron-run-artifacts-tab" tabindex="-1">
          <p v-if="run.collection_reason" class="meta">{{ enumLabel('cron.reasons', run.collection_reason) }}</p>
          <CronRunArtifacts :runID="runID" :details="details" />
        </div>

        <div v-show="activeTab === 'logs'" id="cron-run-logs-panel" class="cron-content" role="tabpanel" aria-labelledby="cron-run-logs-tab">
          <CronRunTasks v-if="activeTab === 'logs'" :runID="runID" :tasks="details.tasks" :last-reconcile="lastReconcile" />
        </div>
      </template>
    </div>

    <template #footer v-if="details && run">
      <div class="cron-actions">
        <AppButton compact @click="emit('launch', run.job_id, run.spec_summary ? runID : undefined)">
          {{ run.spec_summary ? t('cron.rerun') : t('cron.runNow') }}
        </AppButton>
        <AppButton v-if="details.slot_held && details.can_resolve" compact variant="danger" @click="resolveOpen = true">{{ t('cron.resolveLock') }}</AppButton>
        <AppButton v-if="assistantStore.enabled" compact variant="secondary" @click="askAssistant">{{ t('cron.askAssistant') }}</AppButton>
      </div>
    </template>
  </AppDrawer>

  <CronResolveModal
    v-if="details && resolveOpen" :runID="runID" :details="details"
    @close="resolveOpen = false" @resolved="resolved" @refresh="load"
  />
</template>
