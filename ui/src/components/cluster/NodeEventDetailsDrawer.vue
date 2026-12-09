<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from "vue";

import { fetchClusterJournalEvent } from "../../api/cluster";
import type { ClusterJournalEvent, NodeInfo } from "../../api/types";
import { t } from "../../i18n";
import { journalEventAttributeLabel, journalEventResource, journalSeverityLabel } from "../../utils/clusterJournal";
import { formatDate } from "../../utils/format";
import AppDrawer from "../common/AppDrawer.vue";
import AppTable from "../common/AppTable.vue";

const props = defineProps<{
  open: boolean;
  event: ClusterJournalEvent | null;
  // A timeline may know only the original journal ID and the reporting hostname.
  eventId?: string;
  nodes: Pick<NodeInfo, "id" | "hostname">[];
  titleId: string;
}>();
const emit = defineEmits<{ close: [] }>();
const selectedEvent = ref<ClusterJournalEvent | null>(null);
const loading = ref(false);
const error = ref("");
let request = 0;

const nodeNames = computed(() => new Map(props.nodes.map((node) => [node.id, node.hostname || node.id])));
const sortedAttributes = computed(() => Object.entries(selectedEvent.value?.attributes ?? {})
  .sort(([left], [right]) => left.localeCompare(right)));

function nodeName(event: ClusterJournalEvent): string {
  return nodeNames.value.get(event.node_id) || event.node_id || t("cluster.nodeEvents.unknownNode");
}

watch([() => props.open, () => props.event, () => props.eventId], async ([open, event, eventId]) => {
  const current = ++request;
  selectedEvent.value = open ? event : null;
  loading.value = false;
  error.value = "";
  const id = eventId || event?.id;
  if (!open || !id) return;
  loading.value = true;
  try {
    const details = await fetchClusterJournalEvent(id);
    if (current === request) selectedEvent.value = details;
  } catch (reason) {
    if (current === request) error.value = t("cluster.nodeEvents.detailsLoadError", {
      error: reason instanceof Error ? reason.message : t("common.unknownError"),
    });
  } finally {
    if (current === request) loading.value = false;
  }
}, { immediate: true });

onUnmounted(() => { request++; });
</script>

<template>
  <AppDrawer :open="open" :labelledby="titleId" panel-class="node-event-details-drawer" keep-mounted @close="emit('close')">
    <template #title><h2 :id="titleId">{{ t('cluster.nodeEvents.details') }}</h2></template>
    <div class="node-event-details-body">
      <p v-if="loading && !selectedEvent" class="meta">{{ t('cluster.nodeEvents.loadingDetails') }}</p>
      <p v-if="error" class="meta" role="alert">{{ error }}</p>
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
          <tr><th scope="row">{{ t('cluster.nodeEvents.resource') }}</th><td>{{ journalEventResource(selectedEvent) }}</td></tr>
          <tr v-if="selectedEvent.exit_code !== undefined"><th scope="row">{{ t('cluster.nodeEvents.exitCode') }}</th><td>{{ selectedEvent.exit_code }}</td></tr>
          <tr><th scope="row">{{ t('cluster.nodeEvents.severityReason') }}</th><td><code>{{ selectedEvent.severity_reason }}</code></td></tr>
          <tr><th scope="row">{{ t('cluster.nodeEvents.eventId') }}</th><td><code>{{ selectedEvent.id }}</code></td></tr>
        </AppTable>

        <section class="node-event-details-section">
          <h3>{{ t('cluster.nodeEvents.attributes') }}</h3>
          <dl v-if="sortedAttributes.length > 0" class="node-event-attributes">
            <template v-for="[key, value] in sortedAttributes" :key="key">
              <dt :title="key">{{ journalEventAttributeLabel(key) }}</dt><dd><code>{{ value }}</code></dd>
            </template>
          </dl>
          <p v-else class="meta">{{ t('cluster.nodeEvents.noAttributes') }}</p>
        </section>
      </template>
    </div>
  </AppDrawer>
</template>

<style scoped>
.node-event-details-body { padding: 16px 18px 24px; }
.node-event-details-section { margin-top: 20px; }
.node-event-details-section h3 { margin: 0 0 10px; font-size: .9rem; }
.node-event-attributes { display: grid; grid-template-columns: minmax(110px, auto) minmax(0, 1fr); margin: 0; }
.node-event-attributes dt,
.node-event-attributes dd { min-width: 0; margin: 0; border-bottom: 1px solid var(--border-subtle); padding: 7px 8px; }
.node-event-attributes dt { color: var(--muted); }
.node-event-attributes dd { overflow-wrap: anywhere; }
@media (max-width: 720px) {
  .node-event-details-body { padding: 14px; }
  .node-event-attributes { grid-template-columns: 1fr; }
  .node-event-attributes dt { border-bottom: 0; padding-bottom: 2px; }
  .node-event-attributes dd { padding-top: 2px; }
}
</style>
