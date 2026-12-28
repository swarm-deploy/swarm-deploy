<script setup lang="ts">
import { computed } from "vue";

import { fetchClusterJournalEvents } from "../../api/cluster";
import type { ClusterJournalEvent, SwarmTaskDetails } from "../../api/types";
import { locale, t } from "../../i18n";
import {
  journalEventName,
  journalEventObject,
  journalEventSummary,
  journalSeverityLabel,
  journalSeverityVariant,
} from "../../utils/clusterJournal";
import AppPagination from "../common/AppPagination.vue";
import { AppTableEmpty } from "@swarm-deploy/uikit/source";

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

const attributeLabels = new Set([
  "desired_state", "failing_streak", "health_status", "memory_limit", "network_driver", "restart_count", "signal",
]);

function attributeLabel(key: string): string {
  return attributeLabels.has(key) ? t(`realtime.taskEventAttributes.${key}`) : key;
}

function eventTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return value;
  return date.toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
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
      <AppTableEmpty v-if="loading && events.length === 0" class="realtime-task-events-empty" :message="t('realtime.loadingTaskEvents')" />
      <AppTableEmpty v-else-if="loadingError && events.length === 0" class="realtime-task-events-empty" role="alert">
        {{ t('realtime.loadTaskEventsError', { error: loadingError }) }}
      </AppTableEmpty>
      <AppTableEmpty v-else-if="events.length === 0" class="realtime-task-events-empty" :message="t('realtime.noTaskEvents')" />

      <div v-if="events.length > 0" class="realtime-task-event-columns" aria-hidden="true">
        <span>{{ t('cluster.nodeEvents.time') }}</span>
        <span>{{ t('cluster.nodeEvents.severity') }}</span>
        <span>{{ t('cluster.nodeEvents.summary') }}</span>
      </div>
      <ol v-if="events.length > 0" class="realtime-task-event-list">
        <li v-for="event in events" :key="event.id">
          <details class="realtime-task-event">
            <summary :aria-label="t('cluster.nodeEvents.openDetails', { event: journalEventSummary(event) })">
              <time :datetime="event.occurred_at" :title="event.occurred_at">{{ eventTime(event.occurred_at) }}</time>
              <span
                class="realtime-task-event-severity"
                :class="`realtime-task-event-severity--${journalSeverityVariant(event.severity)}`"
              >
                <span class="realtime-task-event-dot" aria-hidden="true" />
                {{ journalSeverityLabel(event.severity) }}
              </span>
              <span class="realtime-task-event-summary">{{ journalEventSummary(event) }}</span>
              <svg viewBox="0 0 16 16" aria-hidden="true"><path d="m5 6 3 3 3-3" /></svg>
            </summary>

            <dl class="realtime-task-event-details">
              <div><dt>{{ t('cluster.nodeEvents.event') }}</dt><dd><code>{{ journalEventName(event) }}</code></dd></div>
              <div><dt>{{ t('cluster.nodeEvents.object') }}</dt><dd>{{ journalEventObject(event) }}</dd></div>
              <div><dt>{{ t('realtime.nodeId') }}</dt><dd><code>{{ event.node_id || '—' }}</code></dd></div>
              <div><dt>{{ t('realtime.containerId') }}</dt><dd><code>{{ event.container_id || '—' }}</code></dd></div>
              <div v-if="event.exit_code !== undefined"><dt>{{ t('realtime.exitCode') }}</dt><dd>{{ event.exit_code }}</dd></div>
            </dl>

            <dl v-if="sortedAttributes(event).length > 0" class="realtime-task-event-attributes">
              <template v-for="[key, value] in sortedAttributes(event)" :key="key">
                <dt :title="key">{{ attributeLabel(key) }}</dt><dd><code>{{ value }}</code></dd>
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
.realtime-task-events { min-width: 0; padding: 0 0 14px; }
.realtime-task-event-columns, .realtime-task-event summary { display: grid; grid-template-columns: 84px 70px minmax(0, 1fr) 16px; align-items: center; gap: 8px; }
.realtime-task-event-columns { min-height: 28px; border-bottom: 1px solid var(--border-default); color: var(--muted); font-size: .68rem; padding: 0 14px; }
.realtime-task-event-list { margin: 0; padding: 0; list-style: none; }
.realtime-task-event { min-width: 0; border-bottom: 1px solid var(--border-subtle); }
.realtime-task-event summary { min-height: 44px; padding: 7px 14px; cursor: pointer; list-style: none; }
.realtime-task-event summary::-webkit-details-marker { display: none; }
.realtime-task-event summary:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 2px; }
.realtime-task-event[open] summary { background: var(--surface-card-muted); }
.realtime-task-event summary:hover { background: var(--surface-hover-strong); }
.realtime-task-event summary > time { color: var(--muted); font: .68rem var(--log-mono); white-space: nowrap; }
.realtime-task-event-severity { display: inline-flex; align-items: center; gap: 5px; font-size: .68rem; font-weight: 600; white-space: nowrap; }
.realtime-task-event-dot { flex: 0 0 6px; width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.realtime-task-event-severity--success { color: var(--success); }
.realtime-task-event-severity--warning { color: var(--warning); }
.realtime-task-event-severity--error { color: var(--error); }
.realtime-task-event-severity--info { color: var(--info); }
.realtime-task-event-severity--neutral { color: var(--muted); }
.realtime-task-event-summary { min-width: 0; color: var(--text); font-size: .76rem; overflow-wrap: anywhere; }
.realtime-task-event summary > svg { width: 16px; height: 16px; fill: none; stroke: var(--muted); stroke-width: 1.7; stroke-linecap: round; stroke-linejoin: round; transition: transform 150ms ease; }
.realtime-task-event[open] summary > svg { transform: rotate(180deg); }
.realtime-task-event-details { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 14px; margin: 0; border-top: 1px solid var(--border-subtle); background: var(--surface-card-muted); padding: 10px 24px; }
.realtime-task-event-details > div { min-width: 0; display: grid; gap: 3px; }
.realtime-task-event-details dt, .realtime-task-event-attributes dt { color: var(--muted); font-size: .66rem; }
.realtime-task-event-details dd, .realtime-task-event-attributes dd { min-width: 0; margin: 0; font-size: .7rem; overflow-wrap: anywhere; }
.realtime-task-event-attributes { display: grid; grid-template-columns: minmax(90px, auto) minmax(0, 1fr); margin: 0; border-top: 1px solid var(--border-subtle); background: var(--surface-card-muted); padding: 8px 24px 10px; }
.realtime-task-event-attributes dt, .realtime-task-event-attributes dd { min-width: 0; margin: 0; padding: 4px 6px; }
.realtime-task-events-empty { margin-inline: 14px; }
.realtime-task-events-error { margin: 10px 14px 0; color: var(--warning); font-size: .72rem; }
.realtime-task-events-pagination { justify-content: center; margin-inline: 14px; }

@media (max-width: 460px) {
  .realtime-task-event-columns, .realtime-task-event summary { grid-template-columns: 74px 58px minmax(0, 1fr) 16px; gap: 6px; }
  .realtime-task-event summary > time, .realtime-task-event-severity { font-size: .62rem; }
  .realtime-task-event-details { grid-template-columns: minmax(0, 1fr); }
}
</style>
