<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

import { fetchClusterJournalEvents } from "../api/cluster";
import { fetchServices } from "../api/services";
import type {
  ClusterJournalEvent,
  ClusterJournalSeverity,
  NodeInfo,
  ServiceInfo,
} from "../api/types";
import NodeEventDetailsDrawer from "../components/cluster/NodeEventDetailsDrawer.vue";
import NodeEventSeverityBadge from "../components/cluster/NodeEventSeverityBadge.vue";
import AppFilterPanel from "../components/common/AppFilterPanel.vue";
import AppPagination from "../components/common/AppPagination.vue";
import AppSelect from "../components/common/AppSelect.vue";
import AppTable from "../components/common/AppTable.vue";
import AppTableEmpty from "../components/common/AppTableEmpty.vue";
import { t } from "../i18n";
import {
  formatJournalEventTime,
  journalEventName,
  journalEventObject,
  journalEventResource,
  journalEventSummary,
  journalSeverityLabel,
} from "../utils/clusterJournal";
import { formatDate } from "../utils/format";

type Period = "1h" | "6h" | "24h" | "168h";

const props = defineProps<{ nodes: NodeInfo[]; nodeId?: string }>();
const route = useRoute();
const router = useRouter();

const periods: { value: Period; label: string; milliseconds: number }[] = [
  { value: "1h", label: t("cluster.nodeEvents.lastHour"), milliseconds: 60 * 60 * 1000 },
  { value: "6h", label: t("cluster.nodeEvents.lastSixHours"), milliseconds: 6 * 60 * 60 * 1000 },
  { value: "24h", label: t("cluster.nodeEvents.lastDay"), milliseconds: 24 * 60 * 60 * 1000 },
  { value: "168h", label: t("cluster.nodeEvents.lastWeek"), milliseconds: 7 * 24 * 60 * 60 * 1000 },
];
const severities: ClusterJournalSeverity[] = ["info", "warning", "error", "critical"];
const objectTypes = ["container", "service", "node", "network", "volume", "image", "daemon", "collector"];
const selectedPeriod = ref<Period>(normalizePeriod(route.query.journal_period));
const selectedSeverity = ref<ClusterJournalSeverity | "">(normalizeSeverity(route.query.journal_severity));
const selectedNode = ref(normalizeText(route.query.journal_node));
const selectedObjectType = ref(normalizeObjectType(route.query.journal_type));
const selectedStack = ref(normalizeText(route.query.journal_stack));
const selectedService = ref(normalizeText(route.query.journal_service));
const services = ref<ServiceInfo[]>([]);
const selectedEvent = ref<ClusterJournalEvent | null>(null);
const detailsOpen = ref(false);

const periodOptions = computed(() => periods.map(({ value, label }) => ({ value, label })));
const severityOptions = computed(() => severities.map((value) => ({
  value,
  label: t("cluster.nodeEvents.minimumSeverity", { severity: journalSeverityLabel(value) }),
})));
const nodeOptions = computed(() => props.nodes
  .map((node) => ({ value: node.id, label: node.hostname || node.id, description: node.id }))
  .sort((left, right) => left.label.localeCompare(right.label)));
const objectTypeOptions = computed(() => objectTypes.map((value) => ({ value, label: value })));
const stackOptions = computed(() => [...new Set(services.value.map((service) => service.stack))]
  .sort((left, right) => left.localeCompare(right))
  .map((value) => ({ value, label: value })));
const serviceOptions = computed(() => services.value
  .filter((service) => !selectedStack.value || service.stack === selectedStack.value)
  .sort((left, right) => left.name.localeCompare(right.name))
  .map((service) => ({
    value: journalServiceName(service),
    label: service.name,
    description: selectedStack.value ? undefined : service.stack,
  })));
const nodeNames = computed(() => new Map(props.nodes.map((node) => [node.id, node.hostname || node.id])));
const activeFilterCount = computed(() => [
  selectedPeriod.value !== "24h",
  Boolean(selectedSeverity.value),
  !props.nodeId && Boolean(selectedNode.value),
  Boolean(selectedObjectType.value),
  Boolean(selectedStack.value),
  Boolean(selectedService.value),
].filter(Boolean).length);
const pageQuery = computed(() => ({
  from: selectedPeriodStart(selectedPeriod.value),
  period: selectedPeriod.value,
  severity: selectedSeverity.value,
  node: props.nodeId || selectedNode.value,
  objectType: selectedObjectType.value,
  stack: selectedStack.value,
  service: selectedService.value,
}));

function firstQueryValue(value: unknown): unknown {
  return Array.isArray(value) ? value[0] : value;
}

function normalizeText(value: unknown): string {
  const text = firstQueryValue(value);
  return typeof text === "string" ? text.trim() : "";
}

function normalizePeriod(value: unknown): Period {
  const period = firstQueryValue(value);
  return periods.some((option) => option.value === period) ? period as Period : "24h";
}

function normalizeSeverity(value: unknown): ClusterJournalSeverity | "" {
  const severity = firstQueryValue(value);
  return severities.includes(severity as ClusterJournalSeverity) ? severity as ClusterJournalSeverity : "";
}

function normalizeObjectType(value: unknown): string {
  const objectType = firstQueryValue(value);
  return objectTypes.includes(String(objectType)) ? String(objectType) : "";
}

function journalServiceName(service: ServiceInfo): string {
  return service.stack ? `${service.stack}_${service.name}` : service.name;
}

function nodeName(event: ClusterJournalEvent): string {
  return nodeNames.value.get(event.node_id) || event.node_id || t("cluster.nodeEvents.unknownNode");
}

function formatJournalEventTimeCompact(value: string): string {
  return formatDate(value, { hour: "2-digit", minute: "2-digit" });
}

function selectedPeriodStart(period: Period): string {
  const duration = periods.find((option) => option.value === period)?.milliseconds ?? periods[2].milliseconds;
  return new Date(Date.now() - duration).toISOString();
}

async function loadEvents(query: typeof pageQuery.value, cursor?: string) {
  const response = await fetchClusterJournalEvents({
    from: query.from,
    nodeIDs: query.node ? [query.node] : [],
    stackNames: query.stack ? [query.stack] : [],
    serviceNames: query.service ? [query.service] : [],
    objectTypes: query.objectType ? [query.objectType] : [],
    minimumSeverity: query.severity || undefined,
    limit: 100,
    cursor,
  });
  return { items: Array.isArray(response.events) ? response.events : [], nextCursor: response.nextCursor };
}

function openDetails(event: ClusterJournalEvent): void {
  selectedEvent.value = event;
  detailsOpen.value = true;
}

function closeDetails(): void {
  detailsOpen.value = false;
}

function selectStack(stack: string): void {
  if (stack !== selectedStack.value && selectedService.value) {
    const compatible = !stack || services.value.some(
      (service) => service.stack === stack && journalServiceName(service) === selectedService.value,
    );
    if (!compatible) selectedService.value = "";
  }
  selectedStack.value = stack;
}

async function persistFilters(): Promise<void> {
  const query = { ...route.query };
  const values: [string, string][] = [
    ["journal_period", selectedPeriod.value === "24h" ? "" : selectedPeriod.value],
    ["journal_severity", selectedSeverity.value],
    ["journal_node", props.nodeId ? "" : selectedNode.value],
    ["journal_type", selectedObjectType.value],
    ["journal_stack", selectedStack.value],
    ["journal_service", selectedService.value],
  ];
  let changed = false;
  for (const [key, value] of values) {
    if (value) {
      if (query[key] !== value) changed = true;
      query[key] = value;
    } else if (key in query) {
      changed = true;
      delete query[key];
    }
  }
  if (changed) await router.replace({ query });
}

watch([selectedPeriod, selectedSeverity, selectedNode, selectedObjectType, selectedStack, selectedService], () => {
  void persistFilters();
});

watch(() => route.query, (query) => {
  selectedPeriod.value = normalizePeriod(query.journal_period);
  selectedSeverity.value = normalizeSeverity(query.journal_severity);
  selectedNode.value = normalizeText(query.journal_node);
  selectedObjectType.value = normalizeObjectType(query.journal_type);
  selectedStack.value = normalizeText(query.journal_stack);
  selectedService.value = normalizeText(query.journal_service);
});

onMounted(async () => {
  try {
    const response = await fetchServices();
    services.value = Array.isArray(response.services) ? response.services : [];
  } catch {
    services.value = [];
  }
});
</script>

<template>
  <section class="services-page node-events-page">
    <AppFilterPanel panel-id="node-events-filter-panel" :active-count="activeFilterCount" :columns="nodeId ? 5 : 6">
      <AppSelect v-model="selectedPeriod" :options="periodOptions" :label="t('cluster.nodeEvents.filterPeriod')" />
      <AppSelect
        v-model="selectedSeverity"
        :options="severityOptions"
        :reset-option="{ value: '', label: t('cluster.nodeEvents.allSeverities') }"
        :label="t('cluster.nodeEvents.filterSeverity')"
      />
      <AppSelect
        v-if="!nodeId"
        v-model="selectedNode"
        :options="nodeOptions"
        :reset-option="{ value: '', label: t('cluster.nodeEvents.allNodes') }"
        :label="t('cluster.nodeEvents.filterNode')"
        descriptive
      />
      <AppSelect
        v-model="selectedObjectType"
        :options="objectTypeOptions"
        :reset-option="{ value: '', label: t('cluster.nodeEvents.allObjectTypes') }"
        :label="t('cluster.nodeEvents.filterObjectType')"
      />
      <AppSelect
        :model-value="selectedStack"
        :options="stackOptions"
        :reset-option="{ value: '', label: t('cluster.nodeEvents.allStacks') }"
        :label="t('cluster.nodeEvents.filterStack')"
        searchable
        :search-label="t('common.searchStacks')"
        :search-placeholder="t('common.searchStacks')"
        :empty-message="t('common.noMatchingStacks')"
        @update:model-value="selectStack"
      />
      <AppSelect
        v-model="selectedService"
        :options="serviceOptions"
        :reset-option="{ value: '', label: t('cluster.nodeEvents.allServices') }"
        :label="t('cluster.nodeEvents.filterService')"
        searchable
        :search-label="t('common.searchServices')"
        :search-placeholder="t('common.searchServices')"
        :empty-message="t('common.noMatchingServices')"
        descriptive
      />
    </AppFilterPanel>

    <AppPagination
      :label="t('cluster.nodeEvents.pages')"
      :query="pageQuery"
      :load-page="loadEvents"
      hide-when-empty
      v-slot="{ items: events, loading, error: loadingError }"
    >
      <AppTableEmpty v-if="loading && events.length === 0" :message="t('cluster.nodeEvents.loading')" />
      <AppTableEmpty v-else-if="loadingError && events.length === 0" role="alert">
        {{ t('cluster.nodeEvents.loadError', { error: loadingError }) }}
      </AppTableEmpty>
      <AppTableEmpty v-else-if="events.length === 0" :message="t('cluster.nodeEvents.empty')" />
      <AppTable
        v-else
        fixed
        :table-class="nodeId ? 'node-events-table node-events-table--single-node' : 'node-events-table'"
        wrap-class="node-events-table-wrap"
      >
        <template #head>
          <tr>
            <th>{{ t('cluster.nodeEvents.time') }}</th>
            <th>{{ t('cluster.nodeEvents.severity') }}</th>
            <th v-if="!nodeId">{{ t('cluster.nodeEvents.node') }}</th>
            <th>{{ t('cluster.nodeEvents.event') }}</th>
            <th>{{ t('cluster.nodeEvents.object') }}</th>
            <th>{{ t('cluster.nodeEvents.resource') }}</th>
            <th>{{ t('cluster.nodeEvents.summary') }}</th>
          </tr>
        </template>
        <tr
          v-for="event in events"
          :key="event.id"
          :class="['app-table-row--clickable', 'node-events-row', { 'node-events-row--single-node': !!nodeId }]"
          tabindex="0"
          role="button"
          :aria-label="t('cluster.nodeEvents.openDetails', { event: journalEventName(event) })"
          @click="openDetails(event)"
          @keydown.enter="openDetails(event)"
          @keydown.space.prevent="openDetails(event)"
        >
          <td class="node-event-time">
            <time class="node-event-time-full" :datetime="event.occurred_at">{{ formatJournalEventTime(event.occurred_at) }}</time>
            <time class="node-event-time-compact" :datetime="event.occurred_at">{{ formatJournalEventTimeCompact(event.occurred_at) }}</time>
          </td>
          <td class="node-event-severity">
            <NodeEventSeverityBadge :severity="event.severity" />
          </td>
          <td v-if="!nodeId" class="node-event-node" :title="event.node_id">{{ nodeName(event) }}</td>
          <td class="node-event-name"><code>{{ journalEventName(event) }}</code></td>
          <td class="node-event-object" :title="event.actor_id">{{ journalEventObject(event, nodeNames) }}</td>
          <td class="node-event-resource">{{ journalEventResource(event) }}</td>
          <td class="node-event-summary">{{ journalEventSummary(event) }}</td>
        </tr>
      </AppTable>
      <p v-if="loadingError && events.length > 0" class="meta" role="alert">
        {{ t('cluster.nodeEvents.loadError', { error: loadingError }) }}
      </p>
    </AppPagination>

    <NodeEventDetailsDrawer
      :open="detailsOpen"
      :event="selectedEvent"
      :nodes="nodes"
      title-id="node-event-details-title"
      @close="closeDetails"
    />
  </section>
</template>

<style scoped>
.node-events-page { container: activity / inline-size; min-width: 0; }
:deep(.node-events-table) { min-width: 1080px; }
:deep(.node-events-table th:nth-child(1)),
:deep(.node-events-table td:nth-child(1)) { width: 10%; }
:deep(.node-events-table th:nth-child(2)),
:deep(.node-events-table td:nth-child(2)) { width: 10%; }
:deep(.node-events-table th:nth-child(3)),
:deep(.node-events-table td:nth-child(3)) { width: 14%; }
:deep(.node-events-table th:nth-child(4)),
:deep(.node-events-table td:nth-child(4)) { width: 14%; }
:deep(.node-events-table th:nth-child(5)),
:deep(.node-events-table td:nth-child(5)) { width: 15%; }
:deep(.node-events-table th:nth-child(6)),
:deep(.node-events-table td:nth-child(6)) { width: 16%; }
:deep(.node-events-table th:nth-child(7)),
:deep(.node-events-table td:nth-child(7)) { width: 21%; }
:deep(.node-events-table--single-node) { min-width: 900px; }
:deep(.node-events-table--single-node th:nth-child(1)),
:deep(.node-events-table--single-node td:nth-child(1)) { width: 12%; }
:deep(.node-events-table--single-node th:nth-child(2)),
:deep(.node-events-table--single-node td:nth-child(2)) { width: 10%; }
:deep(.node-events-table--single-node th:nth-child(3)),
:deep(.node-events-table--single-node td:nth-child(3)) { width: 17%; }
:deep(.node-events-table--single-node th:nth-child(4)),
:deep(.node-events-table--single-node td:nth-child(4)) { width: 17%; }
:deep(.node-events-table--single-node th:nth-child(5)),
:deep(.node-events-table--single-node td:nth-child(5)) { width: 19%; }
:deep(.node-events-table--single-node th:nth-child(6)),
:deep(.node-events-table--single-node td:nth-child(6)) { width: 25%; }
.node-event-time { white-space: nowrap; }
.node-event-time-compact { display: none; }
.node-event-name,
.node-event-resource,
.node-event-node,
.node-event-object,
.node-event-summary { overflow-wrap: anywhere; }
@container activity (max-width: 1080px) {
  :deep(.node-events-table-wrap .app-table-scroll) { overflow-x: visible; }
  :deep(.node-events-table) { display: block; min-width: 0; table-layout: auto; }
  :deep(.node-events-table thead) { display: none; }
  :deep(.node-events-table tbody) { display: block; }
  :deep(.node-events-row) {
    display: grid;
    grid-template-columns: 64px minmax(0, 1fr) auto;
    grid-template-rows: repeat(4, auto);
    gap: 3px 12px;
    align-items: start;
    padding: 12px 10px;
    border-bottom: 1px solid var(--border-subtle);
  }
  :deep(.node-events-row--single-node) { grid-template-rows: repeat(3, auto); }
  :deep(.node-events-table .node-events-row > td) {
    width: auto;
    min-width: 0;
    border-bottom: 0;
    padding: 0;
  }
  .node-event-time {
    grid-column: 1;
    grid-row: 1 / span 4;
    padding-top: 1px;
    color: var(--text);
    font-size: 0.84rem;
    font-weight: 500;
  }
  .node-event-time-full { display: none; }
  .node-event-time-compact { display: inline; }
  .node-event-severity {
    grid-column: 3;
    grid-row: 1 / span 4;
    justify-self: end;
  }
  .node-event-name {
    grid-column: 2;
    grid-row: 1;
    overflow-wrap: anywhere;
    font-weight: 600;
    line-height: 1.25;
  }
  .node-event-object {
    grid-column: 2;
    grid-row: 2;
    color: var(--text);
    font-size: 0.84rem;
    line-height: 1.3;
  }
  .node-event-node {
    grid-column: 2;
    grid-row: 3;
    color: var(--muted);
    font-size: 0.78rem;
    line-height: 1.3;
  }
  .node-event-summary {
    grid-column: 2;
    grid-row: 4;
    color: var(--muted);
    font-size: 0.82rem;
    line-height: 1.3;
  }
  :deep(.node-events-row--single-node .node-event-summary) { grid-row: 3; }
  .node-event-resource { display: none; }
}
</style>
