<script setup lang="ts">
import { t } from "../i18n";
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

import { fetchRecommendations } from "../api/overview";
import type { Recommendation, RecommendationSeverity } from "../api/types";
import AppFilterPanel from "../components/common/AppFilterPanel.vue";
import AppSelect from "../components/common/AppSelect.vue";
import { AppStatusBadge, AppTable, AppTableEmpty } from "@swarm-deploy/uikit/source";
import SeverityIcon from "../components/common/SeverityIcon.vue";
import SidebarIcon from "../components/layout/SidebarIcon.vue";
import { recommendationAdvice, recommendationSeverityLabel } from "../utils/recommendationPresentation";

const severityOptions: RecommendationSeverity[] = ["high", "medium", "low"];
const severitySelectOptions = computed(() => severityOptions.map((severity) => ({
  value: severity,
  label: recommendationSeverityLabel(severity),
})));
const severityRank: Record<RecommendationSeverity, number> = {
  high: 0,
  medium: 1,
  low: 2,
};

const severityVariant = { high: "error", medium: "warning", low: "neutral" } as const;

const loading = ref(false);
const loadingError = ref("");
const recommendations = ref<Recommendation[]>([]);
const route = useRoute();
const router = useRouter();
const routeStack = computed(() => typeof route.query.stack_name === "string" ? route.query.stack_name : "");
const selectedStack = ref(routeStack.value);
const selectedSeverity = ref<RecommendationSeverity | "">("");

let requestID = 0;

const activeFilterCount = computed(() => [Boolean(selectedStack.value), Boolean(selectedSeverity.value)].filter(Boolean).length);

const stackOptions = computed(() => Array.from(new Set([
  selectedStack.value,
  ...recommendations.value.map((recommendation) => recommendation.subject.stack),
].filter(Boolean)))
  .sort()
  .map((stack) => ({ value: stack, label: stack })),
);

const visibleRecommendations = computed(() =>
  recommendations.value
    .filter((recommendation) => !selectedStack.value || recommendation.subject.stack === selectedStack.value)
    .filter((recommendation) => !selectedSeverity.value || recommendation.severity === selectedSeverity.value)
    .slice()
    .sort(
      (left, right) =>
        severityRank[left.severity] - severityRank[right.severity] ||
        left.subject.stack.localeCompare(right.subject.stack) ||
        left.subject.service.localeCompare(right.subject.service),
    ),
);

function recommendationKey(recommendation: Recommendation): string {
  return `${recommendation.severity}-${recommendation.subject.stack}-${recommendation.subject.service}-${recommendation.title}`;
}

async function loadRecommendations() {
  loading.value = true;
  loadingError.value = "";
  const currentRequestID = ++requestID;

  try {
    const response = await fetchRecommendations();
    if (currentRequestID !== requestID) {
      return;
    }

    recommendations.value = Array.isArray(response.recommendations) ? response.recommendations : [];
  } catch (error) {
    if (currentRequestID !== requestID) {
      return;
    }

    recommendations.value = [];
    loadingError.value = error instanceof Error ? error.message : t("common.unknownError");
  } finally {
    if (currentRequestID === requestID) {
      loading.value = false;
    }
  }
}

watch(routeStack, (stack) => { selectedStack.value = stack; });
watch(selectedStack, (stack) => {
  if (stack === routeStack.value) return;
  const query = { ...route.query };
  if (stack) query.stack_name = stack;
  else delete query.stack_name;
  void router.replace({ query });
});

onMounted(loadRecommendations);
</script>

<template>
  <section class="services-page recommendations-page">
    <AppFilterPanel panel-id="recommendations-filter-panel" :active-count="activeFilterCount" :columns="2">
      <template #before>
        <h2 class="mobile-title-duplicate">{{ t('recommendations.title') }}</h2>
      </template>
      <AppSelect
        v-model="selectedStack"
        :options="stackOptions"
        :reset-option="{ value: '', label: t('deployments.allStacks') }"
        :label="t('recommendations.filterStack')"
        searchable
        :search-label="t('common.searchStacks')"
        :search-placeholder="t('common.searchStacks')"
        :empty-message="t('common.noMatchingStacks')"
      >
        <template #icon><SidebarIcon class="events-filter-icon" name="services" /></template>
      </AppSelect>
      <AppSelect
        v-model="selectedSeverity"
        :options="severitySelectOptions"
        :reset-option="{ value: '', label: t('activity.allSeverities') }"
        :label="t('recommendations.filterSeverity')"
      >
        <template #icon><SeverityIcon class="events-filter-icon" /></template>
      </AppSelect>
    </AppFilterPanel>

    <AppTableEmpty v-if="loading && recommendations.length === 0" :message="t('recommendations.loading')" />

    <AppTableEmpty v-else-if="loadingError" role="alert">{{ t('recommendations.loadError', { error: loadingError }) }}</AppTableEmpty>

    <AppTableEmpty
      v-else-if="visibleRecommendations.length === 0"
      :message="t('recommendations.emptyFiltered')"
    />

    <AppTable compact :label="t('recommendations.title')" v-else fixed table-class="recommendations-table" class="recommendations-table-wrap">
      <template #head>
        <tr>
          <th>{{ t('activity.severity') }}</th>
          <th>{{ t('recommendations.recommendation') }}</th>
          <th>{{ t('common.service') }}</th>
          <th>{{ t('common.stack') }}</th>
        </tr>
      </template>
      <tr v-for="recommendation in visibleRecommendations" :key="recommendationKey(recommendation)">
        <td>
          <AppStatusBadge compact :variant="severityVariant[recommendation.severity]" filled>
            {{ recommendationSeverityLabel(recommendation.severity) }}
          </AppStatusBadge>
        </td>
        <td>{{ recommendationAdvice(recommendation) }}</td>
        <td :data-label="t('common.service')">{{ recommendation.subject.service || t('recommendations.unknownService') }}</td>
        <td :data-label="t('common.stack')">{{ recommendation.subject.stack || t('overview.unknownStack') }}</td>
      </tr>
    </AppTable>
  </section>
</template>

<style scoped>
.recommendations-page {
  container: recommendations / inline-size;
  width: 100%;
  min-width: 0;
}
.recommendations-page h2 {
  margin-bottom: 14px;
}
.recommendations-table-wrap td {
  overflow-wrap: anywhere;
}
@container recommendations (max-width: 720px) {
  :deep(.recommendations-table),
  :deep(.recommendations-table tbody) { display: block; }
  :deep(.recommendations-table thead) { display: none; }
  :deep(.recommendations-table tr) {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: start;
    gap: 5px 10px;
    padding: 12px 0;
    border-bottom: 1px solid var(--border-subtle);
  }
  :deep(.recommendations-table tr td) { width: auto; padding: 0; border: 0; }
  .recommendations-table-wrap td:first-child { grid-area: 1 / 2; }
  .recommendations-table-wrap td:nth-child(2) { grid-area: 1 / 1; }
  .recommendations-table-wrap td[data-label] { grid-column: 1 / -1; font-size: .78rem; }
  .recommendations-table-wrap td[data-label]::before { content: attr(data-label) " "; color: var(--muted); }
}
</style>
