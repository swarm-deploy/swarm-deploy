<script setup lang="ts">
import { enumLabel, t } from "../i18n";
import { computed, onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";

import ClusterStoragePanel from "../components/cluster/ClusterStoragePanel.vue";
import AppTabs from "../components/common/AppTabs.vue";
import { fetchClusterInfo, fetchNodes } from "../api/cluster";
import type { NodeInfo } from "../api/types";
import AppCard from "../components/common/AppCard.vue";
import NodeLabels from "../components/cluster/NodeLabels.vue";
import NodeEventsView from "./NodeEventsView.vue";
import { formatBytes, formatNanoCPU } from "../utils/format";

type ClusterTab = "nodes" | "events" | "storage";

const nodes = ref<NodeInfo[]>([]);
const journalEnabled = ref(false);
const loading = ref(false);
const loadingError = ref("");
const route = useRoute();
const router = useRouter();
const clusterTabs = computed(() => [
  { value: "nodes", label: t("cluster.nodes"), id: "cluster-nodes-tab", panelId: "cluster-nodes-panel" },
  ...(journalEnabled.value ? [{ value: "storage", label: t("storage.tab"), id: "cluster-storage-tab", panelId: "cluster-storage-panel" }, {
    value: "events", label: t("cluster.eventsTab"), id: "cluster-events-tab", panelId: "cluster-events-panel",
  }] : []),
]);
const activeTab = computed<ClusterTab>(() => journalEnabled.value && (route.query.tab === "events" || route.query.tab === "storage") ? route.query.tab : "nodes");

const possibleStaleNodeIDs = computed(() => {
  const readyWorkers = new Map<string, Set<string>>();
  for (const node of nodes.value) {
    const hostname = normalize(node.hostname);
    if (hostname && !isManager(node) && normalize(node.status) === "ready") {
      const ids = readyWorkers.get(hostname) ?? new Set<string>();
      ids.add(node.id);
      readyWorkers.set(hostname, ids);
    }
  }
  return new Set(nodes.value.filter((node) => {
    const matching = readyWorkers.get(normalize(node.hostname));
    return !isManager(node) && normalize(node.status) === "down" &&
      matching !== undefined && [...matching].some((id) => id !== node.id);
  }).map((node) => node.id));
});

function statusClass(status: string): string {
  return normalize(status) === "ready" ? "node-status-ready" : "node-status-warning";
}

function showNodeStatus(node: NodeInfo): boolean {
  return normalize(node.status) !== "ready";
}

function roleLabel(node: NodeInfo): string {
  const managerStatus = normalize(node.manager_status);
  if (managerStatus === "leader") {
    return t("cluster.leader");
  }
  if (isManager(node)) {
    return t("cluster.manager");
  }

  return t("cluster.worker");
}

function availabilityClass(availability: string): string {
  return normalize(availability) === "drain" ? "node-availability-drain" : "node-availability-pause";
}

function showAvailability(node: NodeInfo): boolean {
  const availability = normalize(node.availability);
  return availability === "drain" || availability === "pause";
}

function nodeCPU(node: NodeInfo): string {
  return node.cpu_nano > 0 ? formatNanoCPU(node.cpu_nano) : t("common.notApplicable");
}

function nodeRAM(node: NodeInfo): string {
  return node.memory_bytes > 0 ? formatBytes(node.memory_bytes) : t("common.notApplicable");
}

function nodeResources(node: NodeInfo): string {
  return t("cluster.cpuAndMemory", { cpu: nodeCPU(node), memory: nodeRAM(node) });
}

function nodeEngine(node: NodeInfo): string {
  return `Docker ${node.engine_version || t("common.notApplicable")}`;
}

function nodePlatform(node: NodeInfo): string {
  return [node.platform_os, node.platform_architecture].filter(Boolean).join("/") || t("common.notApplicable");
}

async function loadNodes() {
  loading.value = true;
  loadingError.value = "";

  try {
    const response = await fetchNodes();
    const nextNodes = Array.isArray(response.nodes) ? response.nodes : [];
    nodes.value = [...nextNodes].sort((left, right) => left.hostname.localeCompare(right.hostname));
  } catch (error) {
    loadingError.value = error instanceof Error ? error.message : t("cluster.loadNodesFailed");
    nodes.value = [];
  } finally {
    loading.value = false;
  }
}

async function loadClusterInfo() {
  try {
    const info = await fetchClusterInfo();
    journalEnabled.value = info.journal_enabled === true;
  } catch {
    journalEnabled.value = false;
  }
}

function selectTab(tab: string): void {
  if (tab !== "nodes" && tab !== "events" && tab !== "storage") return;
  if ((tab === "events" || tab === "storage") && !journalEnabled.value) return;
  const query = { ...route.query };
  if (tab !== "nodes") query.tab = tab;
  else delete query.tab;
  void router.replace({ query });
}

function normalize(value: string): string {
  return value.trim().toLowerCase();
}

function isManager(node: NodeInfo): boolean {
  const managerStatus = normalize(node.manager_status);
  return managerStatus !== "" && managerStatus !== "worker";
}


onMounted(() => {
  void loadClusterInfo();
  void loadNodes();
});
</script>

<template>
  <div class="cluster-page">
    <header class="cluster-header">
      <h2 class="mobile-title-duplicate">{{ t('navigation.cluster') }}</h2>
    </header>
    <AppTabs
      v-if="journalEnabled"
      class="cluster-tabs"
      :model-value="activeTab"
      :tabs="clusterTabs"
      :label="t('cluster.tabs')"
      @update:model-value="selectTab"
    />

    <section
      v-show="activeTab === 'nodes'"
      id="cluster-nodes-panel"
      class="services-page nodes-page"
      role="tabpanel"
      :aria-labelledby="journalEnabled ? 'cluster-nodes-tab' : undefined"
    >
    <div v-if="loading && nodes.length === 0" class="services-empty">
      <p class="meta">{{ t('common.loading') }}</p>
    </div>

    <div v-else-if="loadingError" class="services-empty">
      <p class="meta">{{ t('cluster.loadError', { error: loadingError }) }}</p>
    </div>

    <div v-else-if="nodes.length === 0" class="services-empty">
      <p class="meta">{{ t('cluster.noNodes') }}</p>
    </div>

    <div v-else class="node-list">
      <AppCard v-for="node in nodes" :key="node.id" class="node-card">
        <RouterLink
          class="node-card-link"
          :to="{ name: 'node-details', params: { id: node.id } }"
          :aria-label="t('cluster.openNode', { node: node.hostname || node.id })"
        ><span class="sr-only">{{ node.hostname || node.id }}</span></RouterLink>
        <div class="node-main-row">
          <div class="node-title-group">
            <span class="node-status-dot" :class="statusClass(node.status || '')" aria-hidden="true"></span>
            <h3 class="node-name" :title="node.hostname || t('nodeStates.unknown')">{{ node.hostname || t('nodeStates.unknown') }}</h3>
          </div>

          <div class="node-state-group">
            <span v-if="showNodeStatus(node)" class="node-state-text">
              {{ enumLabel('nodeStates', normalize(node.status) || 'unknown') }}
            </span>
            <span class="node-role">
              {{ roleLabel(node) }}
            </span>
            <span v-if="showAvailability(node)" class="node-availability" :class="availabilityClass(node.availability)">
              {{ enumLabel('nodeStates', normalize(node.availability)) }}
            </span>
          </div>
        </div>

        <p v-if="possibleStaleNodeIDs.has(node.id)" class="node-stale-hint" role="note">
          <strong>{{ t('cluster.staleWorker') }}</strong>
          {{ t('cluster.staleWorkerHint', { command: 'docker node ls' }) }}
        </p>

        <div class="node-meta-list">
          <div class="node-meta-row">
            <span class="node-meta-key">{{ t('cluster.address') }}</span>
            <span class="node-meta-value">{{ node.addr || t('common.notApplicable') }}</span>
          </div>

          <div class="node-meta-row">
            <span class="node-meta-key">{{ t('common.resources') }}</span>
            <span class="node-meta-value">{{ nodeResources(node) }}</span>
          </div>

          <div class="node-meta-row">
            <span class="node-meta-key">{{ t('cluster.engine') }}</span>
            <span class="node-meta-value">{{ nodeEngine(node) }}</span>
          </div>

          <div class="node-meta-row">
            <span class="node-meta-key">{{ t('cluster.platform') }}</span>
            <span class="node-meta-value" :title="nodePlatform(node)">{{ nodePlatform(node) }}</span>
          </div>

          <div class="node-meta-row">
            <span class="node-meta-key">{{ t('common.labels') }}</span>
            <NodeLabels :node="node" compact @updated="loadNodes" />
          </div>
        </div>
      </AppCard>
    </div>

    </section>

    <section v-if="activeTab === 'storage'" id="cluster-storage-panel" role="tabpanel" aria-labelledby="cluster-storage-tab">
      <ClusterStoragePanel />
    </section>

    <section
      v-if="journalEnabled"
      v-show="activeTab === 'events'"
      id="cluster-events-panel"
      role="tabpanel"
      aria-labelledby="cluster-events-tab"
    >
      <NodeEventsView :nodes="nodes" />
    </section>

  </div>
</template>

<style scoped>
.cluster-page { display: grid; gap: 16px; min-width: 0; }
.cluster-header h2 { margin: 0; }

@media (max-width: 900px) {
  .cluster-header { display: none; }
}
</style>
