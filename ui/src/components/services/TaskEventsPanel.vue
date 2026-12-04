<script setup lang="ts">
import { computed } from "vue";

import { fetchClusterJournalEvents } from "../../api/cluster";
import type { ClusterJournalEvent, SwarmTaskDetails } from "../../api/types";
import { t } from "../../i18n";
import {
  formatJournalEventTime,
  journalEventName,
  journalEventObject,
  journalEventSummary,
  journalSeverityLabel,
  journalSeverityVariant,
} from "../../utils/clusterJournal";
import AppPagination from "../common/AppPagination.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";

const props = defineProps<{ task: SwarmTaskDetails }>();

const pageQuery = computed(() => ({
  from: props.task.created_at,
  taskID: props.task.id,
}));

async function loadEvents(query: typeof pageQuery.value, cursor?: string) {
  const response = await fetchClusterJournalEvents({
    from: query.from,
    taskIDs: [query.taskID],
    limit: 50,
    cursor,
  });
  return { items: Array.isArray(response.events) ? response.events : [], nextCursor: response.nextCursor };
}

function sortedAttributes(event: ClusterJournalEvent): [string, string][] {
  return Object.entries(event.attributes ?? {}).sort(([left], [right]) => left.localeCompare(right));
}
</script>

<template>
  <section
    id="task-events-panel"
    class="realtime-task-events"
    role="tabpanel"
    aria-labelledby="task-events-tab"
  >
    <AppPagination
      class="realtime-task-events-pagination"
      :label="t('realtime.taskEventPages')"
      :query="pageQuery"
      :load-page="loadEvents"
      hide-when-empty
      v-slot="{ items: events, loading, error: loadingError }"
    >
      <AppTableEmpty v-if="loading && events.length === 0" :message="t('realtime.loadingTaskEvents')" />
      <AppTableEmpty v-else-if="loadingError && events.length === 0" role="alert">
        {{ t('realtime.loadTaskEventsError', { error: loadingError }) }}
      </AppTableEmpty>
      <AppTableEmpty v-else-if="events.length === 0" :message="t('realtime.noTaskEvents')" />

      <ol v-else class="realtime-task-event-list">
        <li v-for="event in events" :key="event.id">
          <details class="realtime-task-event">
            <summary :aria-label="t('cluster.nodeEvents.openDetails', { event: journalEventName(event) })">
              <time :datetime="event.occurred_at" :title="event.occurred_at">{{ formatJournalEventTime(event.occurred_at) }}</time>
              <span class="realtime-task-event-title">
                <span class="realtime-task-event-heading">
                  <span
                    class="realtime-task-event-severity"
                    :class="`realtime-task-event-severity--${journalSeverityVariant(event.severity)}`"
                  >
                    {{ journalSeverityLabel(event.severity) }}
                  </span>
                  <code>{{ journalEventName(event) }}</code>
                </span>
                <span class="realtime-task-event-summary">{{ journalEventSummary(event) }}</span>
              </span>
              <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m5 6 3 3 3-3" /></svg>
            </summary>

            <dl class="realtime-task-event-details">
              <div><dt>{{ t('cluster.nodeEvents.object') }}</dt><dd>{{ journalEventObject(event) }}</dd></div>
              <div><dt>{{ t('realtime.nodeId') }}</dt><dd><code>{{ event.node_id || '—' }}</code></dd></div>
              <div><dt>{{ t('realtime.containerId') }}</dt><dd><code>{{ event.container_id || '—' }}</code></dd></div>
              <div v-if="event.exit_code !== undefined"><dt>{{ t('realtime.exitCode') }}</dt><dd>{{ event.exit_code }}</dd></div>
            </dl>

            <dl v-if="sortedAttributes(event).length > 0" class="realtime-task-event-attributes">
              <template v-for="[key, value] in sortedAttributes(event)" :key="key">
                <dt>{{ key }}</dt><dd><code>{{ value }}</code></dd>
              </template>
            </dl>
          </details>
        </li>
      </ol>

      <p v-if="loadingError && events.length > 0" class="realtime-task-events-error" role="alert">
        {{ t('realtime.loadTaskEventsError', { error: loadingError }) }}
      </p>
    </AppPagination>
  </section>
</template>

<style scoped>
.realtime-task-events { min-width: 0; padding: 14px; }
.realtime-task-event-list { display: grid; gap: 8px; margin: 0; padding: 0; list-style: none; }
.realtime-task-event { min-width: 0; border: 1px solid var(--border-subtle); border-radius: 7px; background: var(--surface-card); }
.realtime-task-event summary { min-width: 0; display: grid; grid-template-columns: 58px minmax(0, 1fr) 16px; align-items: center; gap: 8px; padding: 10px; cursor: pointer; list-style: none; }
.realtime-task-event summary::-webkit-details-marker { display: none; }
.realtime-task-event summary:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 2px; }
.realtime-task-event summary > time { color: var(--muted); font-size: .68rem; font-variant-numeric: tabular-nums; }
.realtime-task-event-severity { font-size: .68rem; font-weight: 600; white-space: nowrap; }
.realtime-task-event-severity--success { color: var(--success); }
.realtime-task-event-severity--warning { color: var(--warning); }
.realtime-task-event-severity--error { color: var(--error); }
.realtime-task-event-severity--info { color: var(--info); }
.realtime-task-event-severity--neutral { color: var(--muted); }
.realtime-task-event-title { min-width: 0; display: grid; gap: 2px; }
.realtime-task-event-heading { min-width: 0; display: flex; align-items: baseline; gap: 7px; }
.realtime-task-event-title code { min-width: 0; overflow: hidden; color: var(--text); font-size: .72rem; text-overflow: ellipsis; white-space: nowrap; }
.realtime-task-event-summary { min-width: 0; overflow: hidden; color: var(--muted); font-size: .69rem; text-overflow: ellipsis; white-space: nowrap; }
.realtime-task-event summary > svg { width: 16px; height: 16px; fill: none; stroke: var(--muted); stroke-width: 1.7; stroke-linecap: round; stroke-linejoin: round; transition: transform 150ms ease; }
.realtime-task-event[open] summary > svg { transform: rotate(180deg); }
.realtime-task-event-details { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 14px; margin: 0; border-top: 1px solid var(--border-subtle); padding: 10px; }
.realtime-task-event-details > div { min-width: 0; display: grid; gap: 3px; }
.realtime-task-event-details dt, .realtime-task-event-attributes dt { color: var(--muted); font-size: .66rem; }
.realtime-task-event-details dd, .realtime-task-event-attributes dd { min-width: 0; margin: 0; font-size: .7rem; overflow-wrap: anywhere; }
.realtime-task-event-attributes { display: grid; grid-template-columns: minmax(90px, auto) minmax(0, 1fr); margin: 0 10px 10px; border-top: 1px solid var(--border-subtle); padding-top: 8px; }
.realtime-task-event-attributes dt, .realtime-task-event-attributes dd { min-width: 0; margin: 0; padding: 4px 6px; }
.realtime-task-events-error { margin: 10px 0 0; color: var(--warning); font-size: .72rem; }
.realtime-task-events-pagination { justify-content: center; }

@media (max-width: 460px) {
  .realtime-task-event summary { grid-template-columns: 52px minmax(0, 1fr) 16px; gap: 6px; }
  .realtime-task-event-details { grid-template-columns: minmax(0, 1fr); }
}
</style>
