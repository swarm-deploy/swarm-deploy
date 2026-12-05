<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

import {
  fetchClusterJournalEvent,
  fetchClusterJournalEvents,
} from "../api/cluster";
import { fetchServices } from "../api/services";
import type {
  ClusterJournalEvent,
  ClusterJournalSeverity,
  NodeInfo,
  ServiceInfo,
} from "../api/types";
import AppDrawer from "../components/common/AppDrawer.vue";
import AppFilterPanel from "../components/common/AppFilterPanel.vue";
import AppPagination from "../components/common/AppPagination.vue";
import AppSelect from "../components/common/AppSelect.vue";
import AppStatusBadge from "../components/common/AppStatusBadge.vue";
import AppTable from "../components/common/AppTable.vue";
import AppTableEmpty from "../components/common/AppTableEmpty.vue";
import { t } from "../i18n";
import {
  formatJournalEventTime,
  journalEventName,
  journalEventObject,
  journalEventSummary,
  journalSeverityLabel,
  journalSeverityVariant,
} from "../utils/clusterJournal";
import { formatDate } from "../utils/format";

type Period = "1h" | "6h" | "24h" | "168h";

const props = defineProps<{ nodes: NodeInfo[] }>();
const route = useRoute();
const router = useRouter();

const periods: { value: Period; label: string; milliseconds: number }[] = [
  { value: "1h", label: t("cluster.nodeEvents.lastHour"), milliseconds: 60 * 60 * 1000 },
  { value: "6h", label: t("cluster.nodeEvents.lastSixHours"), milliseconds: 6 * 60 * 60 * 1000 },
  { value: "24h", label: t("cluster.nodeEvents.lastDay"), milliseconds: 24 * 60 * 60 * 1000 },
  { value: "168h", label: t("cluster.nodeEvents.lastWeek"), milliseconds: 7 * 24 * 60 * 60 * 1000 },
];
const severities: ClusterJournalSeverity[] = ["info", "warning", "error", "critical"];
const objectTypes = ["container", "network", "volume", "image", "daemon", "collector"];
const selectedPeriod = ref<Period>(normalizePeriod(route.query.journal_period));
const selectedSeverity = ref<ClusterJournalSeverity | "">(normalizeSeverity(route.query.journal_severity));
const selectedNode = ref(normalizeText(route.query.journal_node));
const selectedObjectType = ref(normalizeObjectType(route.query.journal_type));
const selectedStack = ref(normalizeText(route.query.journal_stack));
const selectedService = ref(normalizeText(route.query.journal_service));
const services = ref<ServiceInfo[]>([]);
const selectedEvent = ref<ClusterJournalEvent | null>(null);
const detailsOpen = ref(false);
const detailsLoading = ref(false);
const detailsError = ref("");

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
  Boolean(selectedNode.value),
  Boolean(selectedObjectType.value),
  Boolean(selectedStack.value),
  Boolean(selectedService.value),
].filter(Boolean).length);
const pageQuery = computed(() => ({
  from: selectedPeriodStart(selectedPeriod.value),
  period: selectedPeriod.value,
  severity: selectedSeverity.value,
  node: selectedNode.value,
  objectType: selectedObjectType.value,
  stack: selectedStack.value,
  service: selectedService.value,
}));
const sortedAttributes = computed(() => Object.entries(selectedEvent.value?.attributes ?? {})
  .sort(([left], [right]) => left.localeCompare(right)));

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

function eventResource(event: ClusterJournalEvent): string {
  const prefix = event.stack_name ? `${event.stack_name}_` : "";
  const service = prefix && event.service_name.startsWith(prefix) && event.service_name.length > prefix.length
    ? event.service_name.slice(prefix.length)
    : event.service_name;
  return [event.stack_name, service].filter(Boolean).join(" / ") || "—";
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

async function openDetails(event: ClusterJournalEvent): Promise<void> {
  selectedEvent.value = event;
  detailsOpen.value = true;
  detailsLoading.value = true;
  detailsError.value = "";
  try {
    selectedEvent.value = await fetchClusterJournalEvent(event.id);
  } catch (error) {
    detailsError.value = t("cluster.nodeEvents.detailsLoadError", {
      error: error instanceof Error ? error.message : t("common.unknownError"),
    });
  } finally {
    detailsLoading.value = false;
  }
}

function closeDetails(): void {
  detailsOpen.value = false;
  detailsError.value = "";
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
    ["journal_node", selectedNode.value],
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
    <AppFilterPanel panel-id="node-events-filter-panel" :active-count="activeFilterCount" :columns="6">
      <AppSelect v-model="selectedPeriod" :options="periodOptions" :label="t('cluster.nodeEvents.filterPeriod')" />
      <AppSelect
        v-model="selectedSeverity"
        :options="severityOptions"
        :reset-option="{ value: '', label: t('cluster.nodeEvents.allSeverities') }"
        :label="t('cluster.nodeEvents.filterSeverity')"
      />
      <AppSelect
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
        @update:model-value="selectStack"
      />
      <AppSelect
        v-model="selectedService"
        :options="serviceOptions"
        :reset-option="{ value: '', label: t('cluster.nodeEvents.allServices') }"
        :label="t('cluster.nodeEvents.filterService')"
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
        table-class="node-events-table"
        wrap-class="node-events-table-wrap"
      >
        <template #head>
          <tr>
            <th>{{ t('cluster.nodeEvents.time') }}</th>
            <th>{{ t('cluster.nodeEvents.severity') }}</th>
            <th>{{ t('cluster.nodeEvents.node') }}</th>
            <th>{{ t('cluster.nodeEvents.event') }}</th>
            <th>{{ t('cluster.nodeEvents.object') }}</th>
            <th>{{ t('cluster.nodeEvents.resource') }}</th>
            <th>{{ t('cluster.nodeEvents.summary') }}</th>
          </tr>
        </template>
        <tr
          v-for="event in events"
          :key="event.id"
          class="app-table-row--clickable node-events-row"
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
            <AppStatusBadge
              :variant="journalSeverityVariant(event.severity)"
              filled
              :class="{ 'node-event-critical': event.severity === 'critical' }"
            >
              {{ journalSeverityLabel(event.severity) }}
            </AppStatusBadge>
          </td>
          <td class="node-event-node" :title="event.node_id">{{ nodeName(event) }}</td>
          <td class="node-event-name"><code>{{ journalEventName(event) }}</code></td>
          <td class="node-event-object" :title="event.actor_id">{{ journalEventObject(event) }}</td>
          <td class="node-event-resource">{{ eventResource(event) }}</td>
          <td class="node-event-summary">{{ journalEventSummary(event) }}</td>
        </tr>
      </AppTable>
      <p v-if="loadingError && events.length > 0" class="meta" role="alert">
        {{ t('cluster.nodeEvents.loadError', { error: loadingError }) }}
      </p>
    </AppPagination>

    <AppDrawer
      :open="detailsOpen"
      labelledby="node-event-details-title"
      panel-class="node-event-details-drawer"
      keep-mounted
      @close="closeDetails"
    >
      <template #title><h2 id="node-event-details-title">{{ t('cluster.nodeEvents.details') }}</h2></template>
      <div class="node-event-details-body">
        <p v-if="detailsLoading && !selectedEvent" class="meta">{{ t('cluster.nodeEvents.loadingDetails') }}</p>
        <p v-if="detailsError" class="meta" role="alert">{{ detailsError }}</p>
        <template v-if="selectedEvent">
          <AppTable summary fixed :aria-label="t('cluster.nodeEvents.details')">
            <tr><th scope="row">{{ t('cluster.nodeEvents.occurredAt') }}</th><td>{{ formatDate(selectedEvent.occurred_at) }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.receivedAt') }}</th><td>{{ formatDate(selectedEvent.received_at) }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.severity') }}</th><td>{{ journalSeverityLabel(selectedEvent.severity) }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.node') }}</th><td><code>{{ nodeName(selectedEvent) }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.objectType') }}</th><td><code>{{ selectedEvent.object_type }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.action') }}</th><td><code>{{ selectedEvent.action }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.actorName') }}</th><td>{{ selectedEvent.actor_name || '—' }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.actorId') }}</th><td><code>{{ selectedEvent.actor_id || '—' }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.resource') }}</th><td>{{ eventResource(selectedEvent) }}</td></tr>
            <tr v-if="selectedEvent.exit_code !== undefined"><th scope="row">{{ t('cluster.nodeEvents.exitCode') }}</th><td>{{ selectedEvent.exit_code }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.severityReason') }}</th><td><code>{{ selectedEvent.severity_reason }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.eventId') }}</th><td><code>{{ selectedEvent.id }}</code></td></tr>
          </AppTable>

          <section class="node-event-details-section">
            <h3>{{ t('cluster.nodeEvents.attributes') }}</h3>
            <dl v-if="sortedAttributes.length > 0" class="node-event-attributes">
              <template v-for="[key, value] in sortedAttributes" :key="key">
                <dt>{{ key }}</dt><dd><code>{{ value }}</code></dd>
              </template>
            </dl>
            <p v-else class="meta">{{ t('cluster.nodeEvents.noAttributes') }}</p>
          </section>

        </template>
      </div>
    </AppDrawer>
  </section>
</template>

<style scoped>
.node-events-page { min-width: 0; }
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
.node-event-time { white-space: nowrap; }
.node-event-time-compact { display: none; }
.node-event-node,
.node-event-object,
.node-event-summary { overflow-wrap: anywhere; }
.node-event-severity :deep(.app-status-badge) {
  min-width: 52px;
  justify-content: center;
  border: 0;
  padding: 4px 8px 3px;
  color: var(--text-on-status);
  font-size: 0.72rem;
  font-weight: 700;
  text-transform: uppercase;
}
.node-event-severity :deep(.app-status-badge--info) { background: var(--status-neutral-bg); }
.node-event-severity :deep(.app-status-badge--warning) { background: var(--status-warning-bg); }
.node-event-severity :deep(.app-status-badge--error) { background: var(--status-error-bg); }
.node-event-severity :deep(.node-event-critical) {
  color: var(--text-on-accent);
  background: var(--status-critical-bg);
}
.node-event-details-body { padding: 16px 18px 24px; }
.node-event-details-section { margin-top: 20px; }
.node-event-details-section h3 { margin: 0 0 10px; font-size: .9rem; }
.node-event-attributes { display: grid; grid-template-columns: minmax(110px, auto) minmax(0, 1fr); margin: 0; }
.node-event-attributes dt,
.node-event-attributes dd { min-width: 0; margin: 0; border-bottom: 1px solid var(--border-subtle); padding: 7px 8px; }
.node-event-attributes dt { color: var(--muted); }
.node-event-attributes dd { overflow-wrap: anywhere; }
@media (max-width: 720px) {
  :deep(.node-events-table-wrap .app-table-scroll) { overflow-x: visible; }
  :deep(.node-events-table) { min-width: 0; table-layout: auto; }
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
  .node-event-resource { display: none; }
  .node-event-details-body { padding: 14px; }
  .node-event-attributes { grid-template-columns: 1fr; }
  .node-event-attributes dt { border-bottom: 0; padding-bottom: 2px; }
  .node-event-attributes dd { padding-top: 2px; }
}
</style>
