<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

import { ApiError } from "../api/client";
import { fetchClusterInfo, fetchClusterJournalEvents, fetchNode } from "../api/cluster";
import { fetchNodeTopConsumers, type NodeHeadroom } from "../api/resourceProfiles";
import { fetchSwarmServices, fetchSwarmServiceTasks, fetchSwarmTask } from "../api/services";
import type { ClusterJournalEvent, NodeInfo, ServiceRealtimeTask, SwarmService, SwarmTaskDetails } from "../api/types";
import NodeEventDetailsDrawer from "../components/cluster/NodeEventDetailsDrawer.vue";
import NodeEventSeverityBadge from "../components/cluster/NodeEventSeverityBadge.vue";
import NodeLabels from "../components/cluster/NodeLabels.vue";
import AppButton from "../components/common/AppButton.vue";
import AppCopyButton from "../components/common/AppCopyButton.vue";
import AppDrawer from "../components/common/AppDrawer.vue";
import AppInfoPopover from "../components/common/AppInfoPopover.vue";
import AppPanel from "../components/common/AppPanel.vue";
import AppStatusBadge from "../components/common/AppStatusBadge.vue";
import AppTable from "../components/common/AppTable.vue";
import AppTableEmpty from "../components/common/AppTableEmpty.vue";
import NodeStoragePanel from "../components/cluster/NodeStoragePanel.vue";
import AppTabs from "../components/common/AppTabs.vue";
import DeploymentIcon from "../components/overview/DeploymentIcon.vue";
import TaskDetailsPanel from "../components/services/TaskDetailsPanel.vue";
import TaskStatusBadge from "../components/services/TaskStatusBadge.vue";
import { enumLabel, t } from "../i18n";
import { usePageStore } from "../stores/page";
import { journalEventName, journalEventSummary } from "../utils/clusterJournal";
import { formatBytes, formatDate, formatNanoCPU, formatRelativeTime } from "../utils/format";
import NodeEventsView from "./NodeEventsView.vue";

type NodeTab = "overview" | "tasks" | "events" | "storage";
interface NodeTaskRow { service: SwarmService; task: ServiceRealtimeTask }

const route = useRoute();
const router = useRouter();
const pageStore = usePageStore();
const nodeID = computed(() => String(route.params.id ?? ""));
const node = ref<NodeInfo | null>(null);
const loading = ref(true);
const loadError = ref("");
const notFound = ref(false);
const journalEnabled = ref(false);
const headroom = ref<NodeHeadroom | null>(null);
const tasks = ref<NodeTaskRow[]>([]);
const tasksLoading = ref(true);
const tasksError = ref("");
const events = ref<ClusterJournalEvent[]>([]);
const eventsLoading = ref(false);
const eventsError = ref("");
const selectedPreviewEvent = ref<ClusterJournalEvent | null>(null);
const previewEventOpen = ref(false);
const taskDrawerOpen = ref(false);
const selectedTask = ref<SwarmTaskDetails | null>(null);
const selectedTaskLoading = ref(false);
const selectedTaskError = ref("");
let request = 0;
let taskRequest = 0;

const tabs = computed(() => [
  { value: "overview", label: t("common.overview"), id: "node-overview-tab", panelId: "node-overview-panel" },
  { value: "tasks", label: t("cluster.nodeDetails.tasks"), id: "node-tasks-tab", panelId: "node-tasks-panel" },
  ...(journalEnabled.value ? [{ value: "storage", label: t("storage.tab"), id: "node-storage-tab", panelId: "node-storage-panel" }, { value: "events", label: t("cluster.eventsTab"), id: "node-events-tab", panelId: "node-events-panel" }] : []),
]);
const activeTab = computed<NodeTab>(() => {
  if (route.query.tab === "storage" && journalEnabled.value) return "storage";
  if (route.query.tab === "tasks") return "tasks";
  if (route.query.tab === "events" && journalEnabled.value) return "events";
  return "overview";
});
const roleLabel = computed(() => {
  const status = node.value?.manager_status.trim().toLowerCase();
  if (status === "leader") return t("cluster.leader");
  return status && status !== "worker" ? t("cluster.manager") : t("cluster.worker");
});
const statusVariant = computed(() => node.value?.status.trim().toLowerCase() === "ready" ? "success" : "error");
const platformLabel = computed(() => [node.value?.platform_os, node.value?.platform_architecture].filter(Boolean).join(" / "));
const runningTasks = computed(() => tasks.value.filter(({ task }) => task.current_state.toLowerCase() === "running").length);
const availableCPU = computed(() => headroom.value?.free_cpu ?? ((node.value?.cpu_nano ?? 0) / 1e9));
const availableRAM = computed(() => headroom.value ? headroom.value.free_mem_mb * 1024 * 1024 : (node.value?.memory_bytes ?? 0));
const resourceTooltip = computed(() => t(headroom.value ? "cluster.nodeDetails.resourceSource" : "cluster.nodeDetails.resourceFallback"));

function selectTab(tab: string): void {
  if (tab !== "overview" && tab !== "tasks" && tab !== "events" && tab !== "storage") return;
  if ((tab === "events" || tab === "storage") && !journalEnabled.value) return;
  const query = { ...route.query };
  if (tab === "overview") delete query.tab;
  else query.tab = tab;
  void router.replace({ query });
}

async function loadTasks(id: string, current: number): Promise<void> {
  tasksLoading.value = true;
  tasksError.value = "";
  try {
    const response = await fetchSwarmServices({ nodeIDs: [id] });
    if (current !== request) return;
    const services = response.services ?? [];
    const results = await Promise.allSettled(services.map((service) => fetchSwarmServiceTasks(service.id)));
    if (current !== request) return;
    const rows: NodeTaskRow[] = [];
    let failed = false;
    results.forEach((result, index) => {
      if (result.status === "rejected") { failed = true; return; }
      for (const task of result.value.tasks ?? []) {
        if (task.node === id) rows.push({ service: services[index], task });
      }
    });
    tasks.value = rows.sort((a, b) => (b.task.created_at ?? "").localeCompare(a.task.created_at ?? ""));
    if (failed) tasksError.value = t("cluster.nodeDetails.partialTasks");
  } catch (error) {
    if (current === request) tasksError.value = error instanceof Error ? error.message : t("cluster.nodeDetails.tasksFailed");
  } finally {
    if (current === request) tasksLoading.value = false;
  }
}

async function loadResources(id: string, current: number): Promise<void> {
  headroom.value = null;
  try {
    const response = await fetchNodeTopConsumers(id);
    if (current === request) headroom.value = response.headroom ?? null;
  } catch { /* Node snapshot capacity remains the fallback. */ }
}

async function loadEvents(id: string, current: number): Promise<void> {
  eventsLoading.value = true;
  eventsError.value = "";
  try {
    const response = await fetchClusterJournalEvents({
      from: new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString(), nodeIDs: [id], minimumSeverity: "warning", limit: 3,
    });
    if (current === request) events.value = response.events ?? [];
  } catch (error) {
    if (current === request) eventsError.value = error instanceof Error ? error.message : t("cluster.nodeDetails.eventsFailed");
  } finally {
    if (current === request) eventsLoading.value = false;
  }
}

async function refreshNode(): Promise<void> {
  const current = request;
  try {
    const updated = await fetchNode(nodeID.value);
    if (current === request) node.value = updated;
  } catch (error) {
    if (current === request) loadError.value = error instanceof Error ? error.message : t("cluster.nodeDetails.loadFailed");
  }
}

async function openTask(taskID: string): Promise<void> {
  const current = ++taskRequest;
  taskDrawerOpen.value = true;
  selectedTask.value = null;
  selectedTaskLoading.value = true;
  selectedTaskError.value = "";
  try {
    const details = await fetchSwarmTask(taskID);
    if (current === taskRequest) selectedTask.value = details;
  } catch (error) {
    if (current === taskRequest) selectedTaskError.value = error instanceof Error ? error.message : t("cluster.nodeDetails.taskDetailsFailed");
  } finally {
    if (current === taskRequest) selectedTaskLoading.value = false;
  }
}

watch(nodeID, async (id, _, onCleanup) => {
  const current = ++request;
  onCleanup(() => { request++; });
  node.value = null;
  pageStore.setTitle("");
  loading.value = true;
  loadError.value = "";
  notFound.value = false;
  journalEnabled.value = false;
  tasks.value = [];
  events.value = [];
  selectedPreviewEvent.value = null;
  previewEventOpen.value = false;
  headroom.value = null;
  tasksError.value = "";
  eventsError.value = "";
  taskDrawerOpen.value = false;
  taskRequest++;
  const [nodeResult, clusterResult] = await Promise.allSettled([fetchNode(id), fetchClusterInfo()]);
  if (current !== request) return;
  if (nodeResult.status === "rejected") {
    notFound.value = nodeResult.reason instanceof ApiError && nodeResult.reason.status === 404;
    if (!notFound.value) loadError.value = nodeResult.reason instanceof Error ? nodeResult.reason.message : t("cluster.nodeDetails.loadFailed");
    loading.value = false;
    return;
  }
  node.value = nodeResult.value;
  pageStore.setTitle(nodeResult.value.hostname || id);
  journalEnabled.value = clusterResult.status === "fulfilled" && clusterResult.value.journal_enabled === true;
  loading.value = false;
  void loadTasks(id, current);
  if (journalEnabled.value) {
    void loadResources(id, current);
    void loadEvents(id, current);
  }
}, { immediate: true });

onUnmounted(() => { request++; taskRequest++; pageStore.setTitle(""); });
</script>

<template>
  <section class="services-page service-details-page node-details-page">
    <header class="node-heading">
      <DeploymentIcon name="node" class="node-heading-icon" />
      <div class="node-heading-content">
        <RouterLink :to="{ name: 'cluster' }" class="service-inline-link">{{ t('navigation.cluster') }}</RouterLink>
        <div class="node-heading-summary">
          <h2>{{ node?.hostname || nodeID }}</h2>
          <template v-if="node">
            <AppStatusBadge>{{ roleLabel }}</AppStatusBadge>
            <AppStatusBadge :variant="statusVariant" dot>{{ enumLabel('nodeStates', node.status || 'unknown') }}</AppStatusBadge>
            <AppStatusBadge v-if="node.availability !== 'active'" variant="warning">{{ enumLabel('nodeStates', node.availability) }}</AppStatusBadge>
          </template>
        </div>
      </div>
    </header>

    <AppTableEmpty v-if="loading" role="status" :message="t('cluster.nodeDetails.loading')" />
    <AppTableEmpty v-else-if="notFound" role="alert" :message="t('cluster.nodeDetails.notFound')" />
    <AppTableEmpty v-else-if="loadError" role="alert" :message="loadError" />

    <template v-else-if="node">
      <AppTabs class="node-tabs" :model-value="activeTab" :tabs="tabs" :label="t('cluster.nodeDetails.tabs')" @update:model-value="selectTab" />

      <div v-show="activeTab === 'overview'" id="node-overview-panel" class="node-dossier" role="tabpanel" aria-labelledby="node-overview-tab">
        <div class="node-primary">
          <AppPanel tag="section" class="detail-section" aria-labelledby="node-metadata-title">
            <template #header><h3 id="node-metadata-title">{{ t('cluster.nodeDetails.information') }}</h3></template>
            <AppTable summary fixed :aria-label="t('cluster.nodeDetails.information')">
              <template #colgroup><colgroup><col class="node-metadata-label" /><col /></colgroup></template>
              <tr><th scope="row">ID</th><td><span class="node-copy-value"><code>{{ node.id }}</code><AppCopyButton :value="node.id" :label="t('cluster.nodeDetails.copyID')" /></span></td></tr>
              <tr><th scope="row">{{ t('cluster.address') }}</th><td>{{ node.addr || t('common.notApplicable') }}</td></tr>
              <tr><th scope="row">{{ t('cluster.nodeDetails.role') }}</th><td>{{ roleLabel }}</td></tr>
              <tr><th scope="row">{{ t('common.status') }}</th><td>{{ enumLabel('nodeStates', node.status || 'unknown') }}</td></tr>
              <tr><th scope="row">{{ t('cluster.nodeDetails.availability') }}</th><td>{{ enumLabel('nodeStates', node.availability || 'unknown') }}</td></tr>
              <tr><th scope="row">{{ t('cluster.nodeDetails.operatingSystem') }}</th><td>{{ platformLabel || t('common.notApplicable') }}</td></tr>
              <tr><th scope="row">{{ t('cluster.engine') }}</th><td>{{ node.engine_version ? `Docker ${node.engine_version}` : t('common.notApplicable') }}</td></tr>
              <tr><th scope="row">{{ t('common.labels') }}</th><td><NodeLabels :node="node" @updated="refreshNode" /></td></tr>
            </AppTable>
          </AppPanel>
          <AppPanel tag="section" class="detail-section" aria-labelledby="node-resources-title">
            <template #header><h3 id="node-resources-title">{{ t('common.resources') }}</h3></template>
            <AppTable summary fixed wrap-class="node-resources-table" :aria-label="t('common.resources')">
              <tr><th scope="row">CPU</th><td>{{ node.cpu_nano > 0 ? formatNanoCPU(node.cpu_nano) : t('common.notApplicable') }} {{ t('cluster.nodeDetails.total') }}</td></tr>
              <tr><th scope="row">RAM</th><td>{{ node.memory_bytes > 0 ? formatBytes(node.memory_bytes) : t('common.notApplicable') }} {{ t('cluster.nodeDetails.total') }}</td></tr>
              <tr><th scope="row">{{ t('cluster.nodeDetails.availableCPU') }} <AppInfoPopover id="node-available-cpu-tooltip" :label="t('cluster.nodeDetails.availableCPU')" compact>{{ resourceTooltip }}</AppInfoPopover></th><td>{{ headroom || node.cpu_nano > 0 ? formatNanoCPU(availableCPU * 1e9) : t('common.notApplicable') }}</td></tr>
              <tr><th scope="row">{{ t('cluster.nodeDetails.availableRAM') }} <AppInfoPopover id="node-available-ram-tooltip" :label="t('cluster.nodeDetails.availableRAM')" compact>{{ resourceTooltip }}</AppInfoPopover></th><td>{{ headroom || node.memory_bytes > 0 ? formatBytes(availableRAM) : t('common.notApplicable') }}</td></tr>
            </AppTable>
          </AppPanel>
        </div>
        <div class="node-related">
          <AppPanel v-if="journalEnabled" tag="section" class="detail-section" aria-labelledby="node-events-preview-title">
            <template #header><h3 id="node-events-preview-title">{{ t('cluster.nodeDetails.importantEvents') }}</h3></template>
            <p v-if="eventsLoading" class="meta">{{ t('cluster.nodeDetails.loadingEvents') }}</p>
            <p v-else-if="eventsError" class="meta" role="status">{{ eventsError }}</p>
            <AppTableEmpty v-else-if="!events.length" :message="t('cluster.nodeDetails.noEvents')" />
            <ul v-else class="node-preview-list">
              <li v-for="event in events" :key="event.id">
                <button
                  type="button"
                  class="node-preview-event"
                  :aria-label="t('cluster.nodeEvents.openDetails', { event: journalEventName(event) })"
                  @click="selectedPreviewEvent = event; previewEventOpen = true"
                >
                  <span class="node-preview-event-severity"><NodeEventSeverityBadge :severity="event.severity" /></span>
                  <span class="node-preview-event-content"><strong>{{ journalEventName(event) }}</strong><small>{{ journalEventSummary(event) }}</small></span>
                  <time :datetime="event.occurred_at" :title="formatDate(event.occurred_at)">{{ formatRelativeTime(event.occurred_at) }}</time>
                </button>
              </li>
            </ul>
            <AppButton v-if="events.length" variant="secondary" compact @click="selectTab('events')">{{ t('cluster.nodeDetails.allEvents') }}</AppButton>
          </AppPanel>
        </div>
      </div>

      <section v-show="activeTab === 'tasks'" id="node-tasks-panel" role="tabpanel" aria-labelledby="node-tasks-tab">
        <AppPanel tag="section" class="detail-section" aria-labelledby="node-task-list-title">
          <template #header><h3 id="node-task-list-title">{{ t('cluster.nodeDetails.tasks') }} <span v-if="!tasksLoading">{{ runningTasks }} / {{ tasks.length }}</span></h3></template>
          <AppTableEmpty v-if="tasksLoading" role="status" :message="t('cluster.nodeDetails.loadingTasks')" />
          <p v-if="tasksError" class="meta" role="status">{{ tasksError }}</p>
          <AppTableEmpty v-if="!tasksLoading && !tasks.length" :message="t('cluster.nodeDetails.noTasks')" />
          <AppTable v-else-if="tasks.length" wrap-class="node-tasks-table" :aria-label="t('cluster.nodeDetails.tasks')">
            <template #head>
              <tr>
                <th>{{ t('common.service') }}</th>
                <th>{{ t('cluster.nodeDetails.task') }}</th>
                <th>{{ t('common.status') }}</th>
                <th>{{ t('common.updated') }}</th>
              </tr>
            </template>
            <tr v-for="row in tasks" :key="row.task.id" class="app-table-row--clickable" @click="openTask(row.task.id)">
              <td>
                <RouterLink
                  v-if="row.service.stack"
                  class="service-inline-link"
                  :to="{ name: 'service-details', params: { stack: row.service.stack, service: row.service.name } }"
                  @click.stop
                >{{ row.service.name }}</RouterLink>
                <span v-else>{{ row.service.name || row.service.full_name }}</span>
              </td>
              <td>
                <button type="button" class="node-task-name" :aria-label="t('cluster.nodeDetails.openTask', { task: row.task.id })">
                  <code>{{ row.service.full_name }}{{ row.task.slot ? `.${row.task.slot}` : '' }}</code>
                </button>
                <small class="node-task-id">{{ row.task.id }}</small>
              </td>
              <td><TaskStatusBadge :state="row.task.current_state" /></td>
              <td><time :datetime="row.task.updated_at" :title="formatDate(row.task.updated_at)">{{ formatRelativeTime(row.task.updated_at) }}</time></td>
            </tr>
          </AppTable>
        </AppPanel>
      </section>

      <section v-if="activeTab === 'storage'" id="node-storage-panel" role="tabpanel" aria-labelledby="node-storage-tab">
        <NodeStoragePanel :key="nodeID" :node-id="nodeID" />
      </section>

      <section v-if="journalEnabled && activeTab === 'events'" id="node-events-panel" role="tabpanel" aria-labelledby="node-events-tab">
        <NodeEventsView :nodes="[node]" :node-id="node.id" />
      </section>
    </template>

    <AppDrawer :open="taskDrawerOpen" labelledby="node-task-drawer-title" keep-mounted @close="taskDrawerOpen = false">
      <template #title><h2 id="node-task-drawer-title">{{ t('cluster.nodeDetails.taskDetails') }}</h2></template>
      <TaskDetailsPanel :task="selectedTask" :loading="selectedTaskLoading" :error="selectedTaskError" />
    </AppDrawer>
    <NodeEventDetailsDrawer
      :open="previewEventOpen"
      :event="selectedPreviewEvent"
      :nodes="node ? [node] : []"
      title-id="node-preview-event-details-title"
      @close="previewEventOpen = false"
    />
  </section>
</template>

<style scoped>
.node-details-page { gap: 20px; }
.node-heading { display: grid; grid-template-columns: auto minmax(0, 1fr); align-items: center; gap: 12px; min-width: 0; }
.node-heading-icon { box-sizing: content-box; width: 24px; height: 24px; padding: 10px; border-radius: 8px; color: var(--muted); background: var(--surface-muted); }
.node-heading-content { min-width: 0; font-size: .84rem; }
.node-heading-summary { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 10px; }
.node-heading-summary h2 { margin: 0; font-size: clamp(1.3rem, 3vw, 1.85rem); overflow-wrap: anywhere; }
.node-dossier { display: grid; grid-template-columns: minmax(0, 3fr) minmax(0, 2fr); gap: 24px; }
.node-primary, .node-related { min-width: 0; display: grid; align-content: start; gap: 18px; }
.node-related { border-inline-start: 1px solid var(--border-subtle); padding-inline-start: 24px; }
.node-copy-value { display: inline-flex; align-items: center; min-width: 0; gap: 6px; }
.node-copy-value code { overflow-wrap: anywhere; }
:deep(.node-metadata-label) { width: 35%; }
:deep(.node-resources-table .app-table-scroll) { overflow: visible; }
:deep(.node-resources-table tbody th) { position: relative; z-index: 1; }
.node-preview-list { list-style: none; padding: 0; margin: 0 0 12px; }
.node-preview-list li { padding: 0; border-bottom: 1px solid var(--border-subtle); }
.node-preview-list li:last-child { border-bottom: 0; }
.node-preview-event { display: flex; align-items: flex-start; gap: 10px; width: 100%; padding: 10px 0; border: 0; border-radius: 0; background: none; color: inherit; text-align: start; cursor: pointer; transition: background-color 120ms ease; }
.node-preview-event-severity { flex: 0 0 94px; }
.node-preview-event:hover,
.node-preview-event:focus-visible { background: var(--surface-hover-soft); transform: none; filter: none; }
.node-preview-event:focus-visible { outline: 1px solid var(--accent-border); outline-offset: -1px; }
.node-preview-event-content { display: grid; min-width: 0; gap: 3px; }
.node-preview-event-content strong { font-size: .82rem; font-weight: 600; overflow-wrap: anywhere; }
.node-preview-event-content small { color: var(--muted); overflow-wrap: anywhere; }
.node-preview-event time { margin-inline-start: auto; white-space: nowrap; color: var(--muted); font-size: .76rem; }
.node-tasks-table :deep(td) { overflow-wrap: anywhere; }
@container service-details-page (max-width: 650px) {
  .node-tasks-table :deep(.app-table),
  .node-tasks-table :deep(tbody) { display: block; }
  .node-tasks-table :deep(thead) { display: none; }
  .node-tasks-table :deep(tr) {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 6px 12px;
    padding: 12px 0;
    border-bottom: 1px solid var(--border-subtle);
  }
  .node-tasks-table :deep(.app-table tr > td) { min-width: 0; padding: 0; border: 0; }
  .node-tasks-table td:first-child { font-weight: 600; }
  .node-tasks-table td:nth-child(2) { grid-column: 1 / -1; color: var(--muted); font-size: .78rem; }
  .node-tasks-table td:nth-child(3) { grid-area: 1 / 2; text-align: right; }
  .node-tasks-table td:last-child { grid-column: 1 / -1; color: var(--muted); font-size: .78rem; }
}
.node-task-name { padding: 0; border: 0; background: none; color: inherit; font: inherit; text-align: left; }
.node-task-name:hover { transform: none; filter: none; }
.node-task-id { display: block; color: var(--muted); overflow-wrap: anywhere; }
@container service-details-page (max-width: 900px) {
  .node-dossier { gap: 16px; }
  .node-related { padding-inline-start: 16px; }
}
@container service-details-page (max-width: 680px) {
  .node-dossier { grid-template-columns: minmax(0, 1fr); }
  .node-related { border-inline-start: 0; padding-inline-start: 0; }
}
@container service-details-page (max-width: 490px) {
  .node-heading-icon { display: none; }
  :deep(.node-metadata-label) { width: clamp(94px, 35%, 126px); }
}
@container service-details-page (max-width: 340px) {
  .node-tabs { gap: 2px; flex-wrap: wrap; }
  .node-tabs :deep(.app-tabs-tab) { padding-inline: 5px; }
}
</style>
