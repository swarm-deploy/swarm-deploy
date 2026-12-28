<script setup lang="ts">
import type { ClusterJournalSeverity } from "../../api/types";
import { journalSeverityLabel, journalSeverityVariant } from "../../utils/clusterJournal";
import { AppStatusBadge } from "@swarm-deploy/uikit/source";

defineProps<{ severity: ClusterJournalSeverity }>();
</script>

<template>
  <AppStatusBadge compact filled :variant="journalSeverityVariant(severity)" :dot="severity === 'critical'">
    {{ journalSeverityLabel(severity) }}
  </AppStatusBadge>
</template>
