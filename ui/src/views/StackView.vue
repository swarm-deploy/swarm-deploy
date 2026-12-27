<script setup lang="ts">
import { deploymentPhase } from "../utils/deployments";
import { formatNumber, plural, t } from "../i18n";
import { computed, onUnmounted, ref, watch } from "vue";
import { useRoute } from "vue-router";

import { fetchAlerts, fetchDeployments, fetchStackResources, fetchStack } from "../api/overview";
import { ApiError } from "../api/client";
import { fetchServices } from "../api/services";
import type { Alert, DeploymentSummary, NetworkInfo, ServiceInfo, StackResourceInfo, StackDetailsResponse } from "../api/types";
import StackDeletionModal from "../components/stack/StackDeletionModal.vue";
import AppActionMenu from "../components/common/AppActionMenu.vue";
import AppButton from "../components/common/AppButton.vue";
import AppPanel from "../components/common/AppPanel.vue";
import AppTableEmpty from "../components/common/AppTableEmpty.vue";
import DeploymentIcon from "../components/overview/DeploymentIcon.vue";
import RecentDeploymentsPanel from "../components/overview/RecentDeploymentsPanel.vue";
import ServicesTable from "../components/overview/ServicesTable.vue";
import SyncPauseModal from "../components/overview/SyncPauseModal.vue";
import DeploymentActivityChart from "../components/stack/DeploymentActivityChart.vue";
import { useOverviewStore } from "../stores/overview";
import { alertTitle } from "../utils/alertPresentation";
import { formatDate, shortCommitHash } from "../utils/format";
import { stackSyncStatus } from "../utils/stackStatus";

const route = useRoute();
const store = useOverviewStore();
const stackName = computed(() => typeof route.params.stack === "string" ? route.params.stack : "");
const stack = ref<StackDetailsResponse | null>(null);
const services = ref<ServiceInfo[]>([]);
const deployments = ref<DeploymentSummary[]>([]);
const alerts = ref<Alert[]>([]);
const networks = ref<NetworkInfo[]>([]);
const secrets = ref<StackResourceInfo[]>([]);
const configs = ref<StackResourceInfo[]>([]);
const loading = ref(false);
const error = ref("");
const servicesError = ref("");
const servicesLoading = ref(false);
const deletionOpen = ref(false);
const gitops = computed(() => stack.value?.gitops);
const deploymentsError = ref("");
const alertsError = ref("");
const resourcesError = ref("");
const syncPauseOpen = ref(false);
const syncStatus = computed(() => stackSyncStatus(gitops.value?.status));
const syncActionLabel = computed(() => {
  if (gitops.value?.stack_pause_active) return t("syncPause.resumeStack");
  if (gitops.value?.deletion_id) return gitops.value.effectively_paused_services ? t("syncPause.directServicePauses") : "";
  return t("common.pauseSync");
});
let request = 0;

function errorMessage(reason: unknown): string {
  return reason instanceof Error ? reason.message : t("common.requestFailed");
}

function deploymentSummary(deployment: DeploymentSummary): string {
  const changed = deployment.summary.added + deployment.summary.changed + deployment.summary.removed;
  if (deployment.status === "failed" && deployment.reason) return deployment.reason;
  if (changed > 0) return plural("stack.changedResources", changed);
  if (deployment.resources.services > 0) {
    const count = deployment.resources.services;
    return plural("stack.processedServices", count);
  }
  return deployment.phase === "completed" ? t("stack.reconciled") : t("stack.phase", { phase: deploymentPhase(deployment.phase) });
}

const recentDeployments = computed(() => deployments.value.map((deployment) => ({
  id: deployment.id,
  status: deployment.status,
  startedAt: deployment.started_at,
  commit: deployment.commit,
  phase: deployment.phase,
  summary: deploymentSummary(deployment),
})));

async function load(refreshDeletion = false) {
  const current = ++request;
  const name = stackName.value;
  stack.value = null;
  services.value = [];
  deployments.value = [];
  alerts.value = [];
  networks.value = [];
  secrets.value = [];
  configs.value = [];
  error.value = "";
  deploymentsError.value = "";
  alertsError.value = "";
  resourcesError.value = "";
  servicesError.value = "";
  servicesLoading.value = false;
  syncPauseOpen.value = false;
  if (!name) { loading.value = false; return; }
  loading.value = true;
  const [, , deploymentResult, alertResult, resourceResult] = await Promise.allSettled([
    loadIdentity(name, current, refreshDeletion), loadServices(name, current), fetchDeployments({ stack: name, limit: 4 }),
    fetchAlerts({ status: "open", stack: name }), fetchStackResources(name),
  ]);
  if (current !== request) return;
  if (deploymentResult.status === "fulfilled") {
    deployments.value = (deploymentResult.value.deployments ?? []).filter((item) => item.stack === name)
      .sort((left, right) => Date.parse(right.started_at) - Date.parse(left.started_at)).slice(0, 4);
  } else deploymentsError.value = errorMessage(deploymentResult.reason);
  if (alertResult.status === "fulfilled") {
    alerts.value = (alertResult.value.alerts ?? []).filter((item) =>
      item.status === "open" && item.resourceType === "stack" && item.resourceId === name);
  } else alertsError.value = errorMessage(alertResult.reason);
  if (resourceResult.status === "fulfilled") {
    networks.value = (resourceResult.value.networks ?? []).filter((item) => item.stack_name === name)
      .sort((left, right) => left.name.localeCompare(right.name));
    secrets.value = resourceResult.value.secrets ?? [];
    configs.value = resourceResult.value.configs ?? [];
  } else resourcesError.value = errorMessage(resourceResult.reason);
}

async function loadIdentity(name: string, pageRequest: number, refreshDeletion: boolean): Promise<void> {
  try {
    const response = await fetchStack(name);
    if (pageRequest === request) {
      stack.value = response;
      const id = response.gitops?.deletion_id;
      if (id && (refreshDeletion || route.query.deletion === id)) deletionOpen.value = true;
    }
  } catch (reason) {
    if (pageRequest !== request) return;
    if (!(reason instanceof ApiError && reason.status === 404)) error.value = errorMessage(reason);
  } finally {
    if (pageRequest === request) loading.value = false;
  }
}

let servicesRequest = 0;
async function loadServices(name = stackName.value, pageRequest = request): Promise<void> {
  const current = ++servicesRequest;
  servicesLoading.value = true;
  servicesError.value = "";
  try {
    const response = await fetchServices({ stack: name });
    if (pageRequest !== request || current !== servicesRequest) return;
    services.value = response.services ?? [];
  } catch (reason) {
    if (pageRequest !== request || current !== servicesRequest) return;
    servicesError.value = errorMessage(reason);
  } finally {
    if (pageRequest === request && current === servicesRequest) servicesLoading.value = false;
  }
}

function openPause(closeMenu: () => void): void {
  closeMenu();
  syncPauseOpen.value = true;
}

async function pauseChanged(): Promise<void> {
  await load();
}

watch(stackName, () => { deletionOpen.value = false; void load(); }, { immediate: true });
onUnmounted(() => { request++; });
</script>

<template>
  <section class="stack-details-page">
    <header v-if="stackName" class="stack-hero">
      <div class="stack-hero-icon"><DeploymentIcon name="stack" /></div>
      <div class="stack-hero-copy">
        <div class="stack-hero-title">
          <h2>{{ stack?.name ?? stackName }}</h2>
          <AppButton v-if="gitops?.deletion_status" compact variant="secondary" @click="deletionOpen = true">
            {{ t("deletion." + gitops.deletion_status) }}
          </AppButton>
          <span v-else-if="gitops && !error" class="stack-state" :class="`stack-state--${syncStatus.kind}`">
            <span class="stack-state-dot" />{{ syncStatus.label }}
          </span>
        </div>
        <dl v-if="gitops && !error" class="stack-hero-metadata">
          <div><dt>{{ t('stack.updatedLabel') }}</dt><dd>{{ formatDate(gitops.last_deploy_at) }}</dd></div>
          <div><dt>{{ t('stack.commitLabel') }}</dt><dd>
            <button v-if="gitops.last_commit" type="button" class="stack-commit-button"
              :aria-label="t('common.openCommit', { commit: shortCommitHash(gitops.last_commit) })"
              @click="store.openCommitDetailsModal(gitops.last_commit)">
              {{ shortCommitHash(gitops.last_commit) }}
            </button>
            <span v-else>{{ t('common.notApplicable') }}</span>
          </dd></div>
        </dl>
      </div>
      <div v-if="stack && gitops && !error" class="stack-hero-actions">
        <button
          type="button"
          v-if="!gitops.deletion_id"
          class="stack-action-button stack-compare-button"
          :aria-label="t('stack.compareState')"
          :title="t('stack.compareState')"
          @click="store.openStackManifestModal(stack.name, gitops.compose_file)"
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M14 2H6a2 2 0 0 0-2 2v16h7" />
            <path d="M14 2v4h4M14 2l4 4v5" />
            <path d="M8 9h6M8 12h3" />
            <circle cx="15" cy="15" r="4.5" />
            <path d="m18.25 18.25 3.25 3.25" />
          </svg>
        </button>
        <AppActionMenu :label="t('stack.actions')">
          <template #default="{ close }">
            <button v-if="syncActionLabel" type="button" @click="openPause(close)">{{ syncActionLabel }}</button>
            <button type="button" @click="close(); deletionOpen = true">{{ t(gitops.deletion_id ? "deletion.review" : "deletion.title") }}</button>
          </template>
        </AppActionMenu>
      </div>
    </header>

    <StackDeletionModal v-if="deletionOpen && gitops" :key="stackName + gitops.deletion_id"
      :stack="stackName" :request-id="gitops.deletion_id"
      @refresh="deletionOpen = false; load(true)" @close="deletionOpen = false" @changed="deletionOpen = false; load()" />
    <AppTableEmpty v-if="loading" role="status" :message="t('stack.loadingStack')" />
    <AppTableEmpty v-else-if="error" role="alert">
      {{ t('stack.loadError', { error }) }} <AppButton variant="secondary" compact @click="load()">{{ t('common.retry') }}</AppButton>
    </AppTableEmpty>
    <AppTableEmpty v-else-if="!stack" :message="t('stack.notFound')" />
    <template v-else>
      <p v-if="gitops?.last_error" class="stack-error" role="alert">{{ gitops.last_error }}</p>

      <dl class="stack-summary" :aria-label="t('stack.summary')">
        <div v-if="gitops" class="stack-summary-health" data-summary="health">
          <DeploymentIcon name="check" class="metric-icon--success" />
          <div>
            <dt>{{ t('stack.serviceHealth') }}</dt>
            <dd><strong>{{ t('common.ratio', { current: formatNumber(gitops.status?.synced ?? 0), total: servicesLoading || servicesError ? t('common.notApplicable') : formatNumber(services.length) }) }}</strong><span>{{ t('stack.syncedCaption') }}</span></dd>
          </div>
        </div>
        <div v-if="gitops" class="stack-summary-drift" :class="{ 'stack-summary-drift--warning': (gitops.status?.out_of_synced ?? 0) > 0 }" data-summary="out-of-sync">
          <DeploymentIcon name="warning" />
          <div>
            <dt>{{ t('stack.outOfSync') }}</dt>
            <dd>{{ formatNumber(gitops.status?.out_of_synced ?? 0) }}</dd>
          </div>
        </div>
        <div class="stack-summary-resources">
          <dt class="sr-only">{{ t('common.resources') }}</dt>
          <dd>
            <span data-summary="networks">
              <DeploymentIcon name="network" />
              <strong>{{ resourcesError ? t('stack.resourceUnavailable', { resource: t('common.networks'), status: t('common.notApplicable') }) : plural('common.networkCount', networks.length) }}</strong>
            </span>
            <span data-summary="secrets">
              <DeploymentIcon name="secret" />
              <strong>{{ resourcesError ? t('stack.resourceUnavailable', { resource: t('common.secrets'), status: t('common.notApplicable') }) : plural('common.secretCount', secrets.length) }}</strong>
            </span>
            <span data-summary="configs">
              <DeploymentIcon name="config" />
              <strong>{{ resourcesError ? t('stack.resourceUnavailable', { resource: t('common.configs'), status: t('common.notApplicable') }) : plural('common.configCount', configs.length) }}</strong>
            </span>
          </dd>
        </div>
      </dl>

      <div class="stack-content-grid">
        <div class="stack-primary">
          <AppPanel tag="section" class="detail-section stack-services-panel" aria-labelledby="stack-services-title">
            <template #header><h3 id="stack-services-title">{{ t('common.services') }}</h3></template>
            <AppTableEmpty v-if="servicesLoading" role="status" :message="t('stack.loadingServices')" />
            <AppTableEmpty v-else-if="servicesError" role="alert">
              {{ t('stack.servicesError', { error: servicesError }) }}
              <AppButton variant="secondary" compact @click="loadServices()">{{ t('common.retry') }}</AppButton>
            </AppTableEmpty>
            <ServicesTable v-else :services="services" min-width="460px" variant="stack-detail" />
          </AppPanel>
          <DeploymentActivityChart :stack="stack.name" />
        </div>
        <div class="stack-related">
          <p v-if="alertsError" class="stack-inline-error" role="alert">{{ t('alerts.loadError', { error: alertsError }) }}</p>
          <AppPanel v-else-if="alerts.length" tag="section" class="detail-section stack-alert-panel" aria-labelledby="stack-alerts-title">
            <template #header><h3 id="stack-alerts-title">{{ t('alerts.activeTitle') }}</h3></template>
            <button v-for="alert in alerts" :key="alert.id" type="button" class="stack-alert-row"
              :aria-label="t('alerts.open', { title: alertTitle(alert) })" @click="store.openAlertDetailsModal(alert)">
              <DeploymentIcon name="warning" /><span>{{ alertTitle(alert) }}</span><time :datetime="alert.updatedAt">{{ formatDate(alert.updatedAt) }}</time>
            </button>
          </AppPanel>
          <RecentDeploymentsPanel
            id="stack-deployments-title"
            class="stack-deployments-panel"
            :title="t('stack.recentDeployments')"
            :link="{ name: 'deployments', query: { stack_name: stack.name } }"
            :deployments="recentDeployments"
            :error="deploymentsError"
          />
        </div>
      </div>

    </template>
    <SyncPauseModal v-if="gitops" :resume-only="!!gitops.deletion_id" :open="syncPauseOpen" :stack="stackName" @close="syncPauseOpen = false" @changed="pauseChanged" />
  </section>
</template>

<style scoped>
.stack-details-page { container: stack-details / inline-size; display: grid; gap: 18px; min-width: 0; }
.stack-hero { display: grid; grid-template-columns: 44px minmax(0, 1fr) auto; align-items: center; gap: 12px; min-width: 0; }
.stack-hero-icon { width: 44px; height: 44px; display: grid; place-items: center; border-radius: 8px; color: var(--muted); background: var(--surface-muted); }
.stack-hero-icon :deep(svg) { width: 24px; height: 24px; }
.stack-hero-copy { min-width: 0; display: grid; gap: 6px; }
.stack-hero-title { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; }
.stack-hero-title h2 { min-width: 0; margin: 0; font-size: 1.45rem; line-height: 1.15; overflow-wrap: break-word; text-wrap: balance; }
.stack-state { display: inline-flex; align-items: center; gap: 8px; min-height: 28px; padding: 4px 8px; border: 0; border-radius: 999px; color: var(--muted); background: var(--surface-muted); font-size: .78rem; font-weight: 500; font-variant-numeric: tabular-nums; }
.stack-state-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--muted); }
.stack-state--synced .stack-state-dot { background: var(--success); }
.stack-state--out-of-sync .stack-state-dot { background: var(--warning); }
.stack-hero-metadata { display: flex; flex-wrap: wrap; gap: 8px 0; margin: 0; color: var(--muted); font-size: .8rem; }
.stack-hero-metadata > div { display: flex; align-items: center; gap: 4px; }
.stack-hero-metadata > div + div::before { content: ""; width: 1px; height: 14px; margin: 0 16px; background: var(--border-subtle); }
.stack-hero-metadata dt, .stack-hero-metadata dd { margin: 0; }
.stack-hero-metadata dd { color: var(--text); }
.stack-hero-actions { display: flex; align-items: center; gap: 6px; }
.stack-action-button { display: grid; place-items: center; width: 34px; height: 34px; padding: 0; border: 1px solid var(--border-default); border-radius: 8px; background: var(--surface-control); color: var(--text); box-shadow: none; }
.stack-action-button svg { width: 18px; height: 18px; fill: none; stroke: currentColor; stroke-width: 1.5; stroke-linecap: round; stroke-linejoin: round; }
.stack-compare-button:hover { transform: none; filter: none; }
.stack-compare-button:focus-visible, .stack-commit-button:focus-visible, .stack-alert-row:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 2px; }
.stack-compare-button:active, .stack-commit-button:active { transform: translateY(1px); }
.stack-compare-button:disabled, .stack-commit-button:disabled, .stack-alert-row:disabled { color: var(--muted); background: var(--surface-muted); opacity: .65; cursor: not-allowed; }
.stack-commit-button { border: 0; background: transparent; color: var(--interactive-primary); padding: 0; border-radius: 3px; font: inherit; font-weight: 650; box-shadow: none; }
.stack-commit-button:hover { color: var(--interactive-primary-hover); transform: none; filter: none; }
.stack-commit-button { white-space: nowrap; }
.stack-error, .stack-inline-error { margin: 0; padding: 12px 16px; border: 1px solid var(--error-border); border-radius: 8px; color: var(--error); background: var(--error-muted); font-size: .84rem; }
.stack-summary { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 24px; margin: 0; padding: 8px 0; border-block: 1px solid var(--border-subtle); }
.stack-summary > div { min-width: 0; }
.stack-summary-health, .stack-summary-drift { display: flex; align-items: center; gap: 8px; }
.stack-summary-health > div { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 8px; }
.stack-summary-drift > div { display: flex; align-items: baseline; gap: 8px; }
.stack-summary :deep(.deployment-icon) { width: 16px; height: 16px; flex: 0 0 auto; color: var(--muted); }
.stack-summary .metric-icon--success { color: var(--success); }
.stack-summary-drift--warning dd { color: var(--warning); }
.stack-summary-drift--warning :deep(.deployment-icon) { color: var(--warning); }
.stack-summary dt { color: var(--muted); font-size: .8rem; }
.stack-summary dd { margin: 0; color: var(--text); font-size: .84rem; font-variant-numeric: tabular-nums; }
.stack-summary-health dd { display: flex; align-items: baseline; gap: 8px; }
.stack-summary-health dd strong { font-size: .84rem; }
.stack-summary-health dd span { color: var(--muted); font-size: .78rem; }
.stack-summary-drift dd { font-weight: 650; }
.stack-summary-resources { display: flex; flex-wrap: wrap; align-items: baseline; gap: 4px 8px; }
.stack-summary-resources dd { display: flex; flex-wrap: wrap; gap: 8px 16px; }
.stack-summary-resources dd > span { display: inline-flex; align-items: center; gap: 8px; color: var(--muted); font-size: .78rem; white-space: nowrap; }
.stack-summary-resources dd :deep(.deployment-icon) { width: 17px; height: 17px; }
.stack-summary-resources strong { color: var(--text); font-size: .84rem; font-weight: 500; }
.stack-content-grid { display: grid; grid-template-columns: minmax(0, 3fr) minmax(0, 2fr); gap: 24px; min-width: 0; }
.stack-primary, .stack-related { min-width: 0; display: grid; align-content: start; gap: 18px; }
.stack-related { border-inline-start: 1px solid var(--border-subtle); padding-inline-start: 24px; }
.stack-services-panel :deep(.app-table th), .stack-services-panel :deep(.app-table td) { height: auto; padding: 8px 6px; background: transparent; font-size: .84rem; }
.stack-services-panel :deep(.app-table tr > :first-child) { padding-inline-start: 0; }
.stack-services-panel :deep(.app-table tr > :last-child) { padding-inline-end: 0; }
.stack-services-panel :deep(.services-stack-table--detail .services-col-name) { width: 35%; }
.stack-services-panel :deep(.services-stack-table--detail .services-col-sync-status) { width: 15%; }
.stack-services-panel :deep(.services-stack-table--detail .services-col-type) { width: 20%; }
.stack-services-panel :deep(.services-stack-table--detail .services-col-version) { width: 30%; }
.stack-services-panel :deep(.services-cell-image) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.stack-services-panel :deep(.stack-service-name-wrap) { display: flex; align-items: center; gap: 8px; min-width: 0; }
.stack-services-panel :deep(.stack-service-sync-error) { white-space: normal; overflow-wrap: anywhere; }
.stack-alert-panel :deep(.app-panel-content) { border-top: 1px solid var(--border-subtle); }
.stack-alert-row { width: 100%; display: grid; grid-template-columns: 16px minmax(0, 1fr); align-items: start; gap: 4px 8px; border: 0; border-bottom: 1px solid var(--border-subtle); border-radius: 0; background: transparent; color: var(--text); padding: 8px 0; text-align: left; box-shadow: none; font-size: .84rem; }
.stack-alert-row > span { overflow-wrap: anywhere; }
.stack-alert-row:hover { transform: none; background: var(--surface-hover); filter: none; }
.stack-alert-row:active { background: var(--surface-hover-strong); }
.stack-alert-row :deep(svg) { width: 16px; height: 16px; color: var(--error); }
.stack-alert-row time { grid-column: 2; color: var(--muted); font-size: .74rem; }
@container stack-details (max-width: 840px) {
  .stack-content-grid { grid-template-columns: minmax(0, 1fr); }
  .stack-related { border-inline-start: 0; padding-inline-start: 0; }
}
@container stack-details (max-width: 490px) {
  .stack-hero { grid-template-columns: minmax(0, 1fr) auto; align-items: start; column-gap: 8px; row-gap: 8px; }
  .stack-hero-icon { display: none; }
  .stack-hero-copy { grid-column: 1; min-width: 0; }
  .stack-hero-title { gap: 8px; }
  .stack-hero-title h2 { min-width: 0; }
  .stack-state { min-height: 24px; padding: 2px 8px; font-size: .75rem; }
  .stack-state-dot { width: 6px; height: 6px; }
  .stack-hero-metadata { display: flex; gap: 4px 8px; min-width: 0; padding-top: 2px; }
  .stack-hero-metadata > div { min-width: 0; }
  .stack-hero-metadata > div + div::before { display: none; }
  .stack-hero-metadata dd { min-width: 0; overflow-wrap: break-word; }
  .stack-hero-actions { grid-column: 2; grid-row: 1; }
  .stack-summary { gap: 8px 16px; }
  .stack-summary-resources dd { gap: 8px 16px; }
  .stack-services-panel :deep(.services-stack-table--detail) { display: block; width: 100%; min-width: 0 !important; table-layout: auto; }
  .stack-services-panel :deep(.services-stack-table--detail colgroup) { display: none; }
  .stack-services-panel :deep(.services-stack-table--detail thead) { display: none; }
  .stack-services-panel :deep(.services-stack-table--detail tbody) { display: block; width: 100%; }
  .stack-services-panel :deep(.services-stack-table--detail tr) { width: 100%; display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 4px 12px; padding: 8px 0; }
  .stack-services-panel :deep(.services-stack-table--detail tr + tr) { border-top: 1px solid var(--border-subtle); }
  .stack-services-panel :deep(.services-stack-table--detail tr:last-child) { border-bottom: 1px solid var(--border-subtle); }
  .stack-services-panel :deep(.services-stack-table--detail td) { max-width: none; height: auto; padding: 0; border: 0; overflow: visible; text-overflow: clip; }
  .stack-services-panel :deep(.services-stack-table--detail tr:last-child > td) { border: 0; }
  .stack-services-panel :deep(.services-cell-name) { grid-column: 1; grid-row: 1; }
  .stack-services-panel :deep(.services-cell-sync-status) { grid-column: 2; grid-row: 1; text-align: right; }
  .stack-services-panel :deep(.services-cell-type) { grid-column: 1; grid-row: 2; color: var(--muted); font-size: .78rem; }
  .stack-services-panel :deep(.services-cell-image) { grid-column: 2; grid-row: 2; color: var(--muted); font-size: .78rem; text-align: right; }
  .stack-services-panel :deep(.app-table-empty-cell) { grid-column: 1 / -1; text-align: left; }
}
@media (prefers-reduced-motion: reduce) {
  .stack-details-page button { transition-duration: 0s; }
}
</style>
