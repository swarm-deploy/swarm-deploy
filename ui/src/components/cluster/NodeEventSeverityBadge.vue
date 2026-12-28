<script setup lang="ts">
import type { ClusterJournalSeverity } from "../../api/types";
import { journalSeverityLabel, journalSeverityVariant } from "../../utils/clusterJournal";
import { AppStatusBadge } from "@swarm-deploy/uikit/source";

defineProps<{ severity: ClusterJournalSeverity }>();
</script>

<template>
  <AppStatusBadge compact
    class="node-event-severity-badge"
    :class="{ 'node-event-critical': severity === 'critical' }"
    :variant="journalSeverityVariant(severity)"
    filled
  >{{ journalSeverityLabel(severity) }}</AppStatusBadge>
</template>

<style scoped>
.node-event-severity-badge {
  min-width: 52px;
  justify-content: center;
  border: 0;
  padding: 4px 8px 3px;
  color: var(--text-on-status);
  font-size: 0.72rem;
  font-weight: 700;
  text-transform: uppercase;
}
.node-event-severity-badge.app-status-badge--info { background: var(--status-neutral-bg); }
.node-event-severity-badge.app-status-badge--warning { background: var(--status-warning-bg); }
.node-event-severity-badge.app-status-badge--error { background: var(--status-error-bg); }
.node-event-severity-badge.node-event-critical {
  color: var(--text-on-accent);
  background: var(--status-critical-bg);
}
</style>
