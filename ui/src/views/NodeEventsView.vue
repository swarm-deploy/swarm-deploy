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
import { locale, t } from "../i18n";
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
const knownReasons = new Set([
  "container_lifecycle", "container_healthy", "container_unhealthy", "container_restarted",
  "container_exited", "container_exit_non_zero", "container_exit_code_unknown", "container_oom",
  "container_terminated", "container_force_killed", "network_event", "volume_event",
  "daemon_reloaded", "event_history_gap", "event_spool_overflow", "unclassified_event",
]);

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
  label: t("cluster.nodeEvents.minimumSeverity", { severity: severityLabel(value) }),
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
    value: service.name,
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

function severityLabel(value: ClusterJournalSeverity): string {
  return t(`cluster.nodeEvents.severities.${value}`);
}

function severityVariant(value: ClusterJournalSeverity): "info" | "warning" | "error" {
  if (value === "warning") return "warning";
  if (value === "error" || value === "critical") return "error";
  return "info";
}

function eventName(event: ClusterJournalEvent): string {
  return [event.object_type, event.action].filter(Boolean).join(" ") || event.action;
}

function eventObject(event: ClusterJournalEvent): string {
  return event.actor_name || event.task_name || event.service_name || event.actor_id || t("cluster.nodeEvents.unknownObject");
}

function eventResource(event: ClusterJournalEvent): string {
  return [event.stack_name, event.service_name].filter(Boolean).join(" / ") || "—";
}

function eventSummary(event: ClusterJournalEvent): string {
  if (knownReasons.has(event.severity_reason)) {
    return t(`cluster.nodeEvents.reasons.${event.severity_reason}`);
  }
  return event.severity_reason || eventName(event);
}

function nodeName(event: ClusterJournalEvent): string {
  return nodeNames.value.get(event.node_id) || event.node_id || t("cluster.nodeEvents.unknownNode");
}

function formatTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return value;
  return date.toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", second: "2-digit" });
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
    const compatible = services.value.some((service) => service.stack === stack && service.name === selectedService.value);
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
    <header class="services-header node-events-header">
      <div>
        <h2>{{ t('cluster.eventsTab') }}</h2>
        <p class="meta">{{ t('cluster.nodeEvents.description') }}</p>
      </div>
    </header>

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
      <AppTable v-else fixed min-width="1080px" table-class="node-events-table">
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
          class="app-table-row--clickable"
          tabindex="0"
          role="button"
          :aria-label="t('cluster.nodeEvents.openDetails', { event: eventName(event) })"
          @click="openDetails(event)"
          @keydown.enter="openDetails(event)"
          @keydown.space.prevent="openDetails(event)"
        >
          <td class="node-event-time"><time :datetime="event.occurred_at">{{ formatTime(event.occurred_at) }}</time></td>
          <td>
            <AppStatusBadge
              :variant="severityVariant(event.severity)"
              filled
              :class="{ 'node-event-critical': event.severity === 'critical' }"
            >
              {{ severityLabel(event.severity) }}
            </AppStatusBadge>
          </td>
          <td class="node-event-node" :title="event.node_id">{{ nodeName(event) }}</td>
          <td><code>{{ eventName(event) }}</code></td>
          <td class="node-event-object" :title="event.actor_id">{{ eventObject(event) }}</td>
          <td>{{ eventResource(event) }}</td>
          <td class="node-event-summary">{{ eventSummary(event) }}</td>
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
            <tr><th scope="row">{{ t('cluster.nodeEvents.severity') }}</th><td>{{ severityLabel(selectedEvent.severity) }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.node') }}</th><td><code>{{ nodeName(selectedEvent) }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.objectType') }}</th><td><code>{{ selectedEvent.object_type }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.action') }}</th><td><code>{{ selectedEvent.action }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.actorName') }}</th><td>{{ selectedEvent.actor_name || '—' }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.actorId') }}</th><td><code>{{ selectedEvent.actor_id || '—' }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.resource') }}</th><td>{{ eventResource(selectedEvent) }}</td></tr>
            <tr v-if="selectedEvent.exit_code !== undefined"><th scope="row">{{ t('cluster.nodeEvents.exitCode') }}</th><td>{{ selectedEvent.exit_code }}</td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.severityReason') }}</th><td><code>{{ selectedEvent.severity_reason }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.eventId') }}</th><td><code>{{ selectedEvent.id }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.producerId') }}</th><td><code>{{ selectedEvent.producer_id }}</code></td></tr>
            <tr><th scope="row">{{ t('cluster.nodeEvents.sequence') }}</th><td>{{ selectedEvent.sequence }}</td></tr>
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

          <section class="node-event-details-section">
            <h3>{{ t('cluster.nodeEvents.raw') }}</h3>
            <pre v-if="selectedEvent.raw" class="node-event-raw"><code>{{ selectedEvent.raw }}</code></pre>
            <p v-else class="meta">{{ t('cluster.nodeEvents.noRaw') }}</p>
          </section>
        </template>
      </div>
    </AppDrawer>
  </section>
</template>

<style scoped>
.node-events-page { min-width: 0; }
.node-events-header { margin-bottom: 0; }
.node-events-header h2 { margin: 0; }
.node-events-header .meta { margin: 4px 0 0; }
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
.node-event-node,
.node-event-object,
.node-event-summary { overflow-wrap: anywhere; }
.node-event-critical { border-color: var(--danger); }
.node-event-details-body { padding: 16px 18px 24px; }
.node-event-details-section { margin-top: 20px; }
.node-event-details-section h3 { margin: 0 0 10px; font-size: .9rem; }
.node-event-attributes { display: grid; grid-template-columns: minmax(110px, auto) minmax(0, 1fr); margin: 0; }
.node-event-attributes dt,
.node-event-attributes dd { min-width: 0; margin: 0; border-bottom: 1px solid var(--border-subtle); padding: 7px 8px; }
.node-event-attributes dt { color: var(--muted); }
.node-event-attributes dd { overflow-wrap: anywhere; }
.node-event-raw { max-height: 280px; overflow: auto; margin: 0; border: 1px solid var(--border-subtle); border-radius: 7px; background: var(--surface-input); padding: 10px; white-space: pre-wrap; overflow-wrap: anywhere; }

@media (max-width: 720px) {
  .node-event-details-body { padding: 14px; }
  .node-event-attributes { grid-template-columns: 1fr; }
  .node-event-attributes dt { border-bottom: 0; padding-bottom: 2px; }
  .node-event-attributes dd { padding-top: 2px; }
}
</style>
