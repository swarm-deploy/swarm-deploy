<script setup lang="ts">
import { t } from "../i18n";
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";

import { AppTabList } from "@swarm-deploy/uikit/source";
import EventsView from "./EventsView.vue";
import AlertsView from "./AlertsView.vue";

type EventsAlertsTab = "alerts" | "events";

const route = useRoute();
const router = useRouter();
const tabs = computed(() => [
  { value: "alerts", label: t("alerts.tab"), id: "alerts-tab", panelId: "alerts-panel" },
  { value: "events", label: t("events.tab"), id: "events-tab", panelId: "events-panel" },
]);
const activeTab = computed<EventsAlertsTab>(() => route.query.tab === "events" ? "events" : "alerts");

function selectTab(tab: string): void {
  if (tab !== "alerts" && tab !== "events") return;
  if (activeTab.value === tab) return;

  const query = { ...route.query };
  query.tab = tab;
  if (tab === "events") delete query.alert_id;
  void router.replace({ query, hash: route.hash });
}
</script>

<template>
  <div class="events-alerts-page">
    <header class="events-alerts-header">
      <h2 class="mobile-title-duplicate">{{ t('navigation.eventsAlerts') }}</h2>
    </header>
    <AppTabList
      :model-value="activeTab"
      :tabs="tabs"
      :label="t('events.tabs')"
      @update:model-value="selectTab"
    />
    <AlertsView v-show="activeTab === 'alerts'" id="alerts-panel" role="tabpanel" aria-labelledby="alerts-tab" tabindex="0" />
    <EventsView v-show="activeTab === 'events'" id="events-panel" role="tabpanel" aria-labelledby="events-tab" tabindex="0" />
  </div>
</template>

<style scoped>
.events-alerts-page {
  display: grid;
  gap: 16px;
  min-width: 0;
}

.events-alerts-header h2 {
  margin: 0;
}

@media (max-width: 900px) {
  .events-alerts-header { display: none; }
}
</style>
