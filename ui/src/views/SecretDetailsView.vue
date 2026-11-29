<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";

import { ApiError } from "../api/client";
import { fetchSecretByName } from "../api/secrets";
import type { SecretDetailsResponse } from "../api/types";
import AppPanel from "../components/common/AppPanel.vue";
import AppTable from "../components/common/AppTable.vue";
import AppTableEmpty from "../components/common/AppTableEmpty.vue";
import { t } from "../i18n";
import { formatDate } from "../utils/format";

const route = useRoute();
const secretName = computed(() => String(route.params.secret ?? ""));
const secret = ref<SecretDetailsResponse | null>(null);
const loading = ref(true);
const unavailable = ref(false);
const error = ref("");

const secretDescription = computed(() => secret.value?.labels?.description ?? "");

const secretLabels = computed(() => {
  const labels = secret.value?.labels;
  if (!labels || typeof labels !== "object") return [];

  return Object.entries(labels)
    .filter(([key]) => key !== "description")
    .sort(([left], [right]) => left.localeCompare(right));
});

const usedByServices = computed(() => {
  const usedBy = secret.value?.used_by;
  return Array.isArray(usedBy) ? usedBy : [];
});

watch(secretName, async (name, _, onCleanup) => {
  let current = true;
  onCleanup(() => { current = false; });

  secret.value = null;
  loading.value = true;
  unavailable.value = false;
  error.value = "";

  try {
    const response = await fetchSecretByName(name);
    if (current) secret.value = response;
  } catch (reason) {
    if (!current) return;
    if (reason instanceof ApiError && reason.status === 404) {
      unavailable.value = true;
    } else {
      error.value = reason instanceof Error ? reason.message : t("secrets.loadDetailsFallback");
    }
  } finally {
    if (current) loading.value = false;
  }
}, { immediate: true });
</script>

<template>
  <section class="services-page secret-details-page">
    <header class="secret-details-header">
      <RouterLink :to="{ name: 'secrets' }" class="assistant-md-link">{{ t('common.secrets') }}</RouterLink>
      <h2 class="mobile-title-duplicate">{{ secret?.name || secretName || t('secrets.details') }}</h2>
    </header>

    <AppTableEmpty v-if="loading" :message="t('secrets.loadingDetails')" />
    <AppTableEmpty v-else-if="unavailable" role="alert">
      {{ t('secrets.notFound', { secret: secretName }) }}
    </AppTableEmpty>
    <AppTableEmpty v-else-if="error" role="alert">
      {{ t('secrets.detailsError', { error }) }}
    </AppTableEmpty>

    <template v-else-if="secret">
      <AppPanel tag="section" class="secret-details-section" aria-labelledby="secret-summary-title">
        <template #header><h3 id="secret-summary-title">{{ t('secrets.summary') }}</h3></template>
        <AppTable summary fixed :aria-label="t('secrets.summary')">
          <tr><th scope="row">ID</th><td><code>{{ secret.id }}</code></td></tr>
          <tr><th scope="row">{{ t('common.name') }}</th><td>{{ secret.name }}</td></tr>
          <tr><th scope="row">{{ t('common.description') }}</th><td>{{ secretDescription || t('common.notApplicable') }}</td></tr>
          <tr><th scope="row">{{ t('secrets.versionId') }}</th><td>{{ secret.version_id }}</td></tr>
          <tr><th scope="row">{{ t('secrets.createdAt') }}</th><td>{{ formatDate(secret.created_at) }}</td></tr>
          <tr><th scope="row">{{ t('secrets.updatedAt') }}</th><td>{{ formatDate(secret.updated_at) }}</td></tr>
          <tr><th scope="row">{{ t('common.driver') }}</th><td>{{ secret.driver || t('common.notApplicable') }}</td></tr>
          <tr><th scope="row">{{ t('secrets.externalPath') }}</th><td>{{ secret.external?.path || t('common.notApplicable') }}</td></tr>
          <tr><th scope="row">{{ t('secrets.externalVersionId') }}</th><td>{{ secret.external?.version_id || t('common.notApplicable') }}</td></tr>
          <tr>
            <th scope="row">{{ t('common.labels') }}</th>
            <td>
              <ul v-if="secretLabels.length > 0" class="event-details secret-details-labels">
                <li v-for="[key, value] in secretLabels" :key="key" class="event-detail">
                  <span class="event-detail-key">{{ key }}</span>
                  <code class="event-detail-value">{{ value }}</code>
                </li>
              </ul>
              <span v-else class="meta">{{ t('common.noLabels') }}</span>
            </td>
          </tr>
        </AppTable>
      </AppPanel>

      <AppPanel tag="section" class="secret-details-section secret-used-by" aria-labelledby="secret-used-by-title">
        <template #header><h3 id="secret-used-by-title">{{ t('secrets.usedByServices') }}</h3></template>
        <ul v-if="usedByServices.length > 0" class="secret-used-by-list">
          <li v-for="usage in usedByServices" :key="`${usage.stack}/${usage.service}/${usage.target || ''}`">
            <RouterLink
              class="secret-used-by-service"
              :to="{ name: 'service-details', params: { stack: usage.stack, service: usage.service } }"
            >
              <span>{{ usage.stack }} / {{ usage.service }}</span>
              <code v-if="usage.target">{{ usage.target }}</code>
            </RouterLink>
          </li>
        </ul>
        <p v-else class="meta secret-used-by-empty">{{ t('secrets.unused') }}</p>
      </AppPanel>
    </template>
  </section>
</template>

<style scoped>
.secret-details-header { display: grid; justify-items: start; gap: 5px; }
.secret-details-header h2 { margin: 0; font-size: 1.35rem; overflow-wrap: anywhere; }
.secret-details-section :deep(.app-panel-header) { padding: 14px 16px; background: var(--surface-panel-header); }
.secret-details-section :deep(.app-panel-header h3) { margin: 0; font-size: .95rem; }
.secret-details-labels { margin-top: 0; }
.secret-used-by :deep(.app-panel-content) { padding: 12px 16px 16px; }
.secret-used-by :deep(.secret-used-by-service) { text-decoration: none; }
.secret-used-by-empty { margin: 0; }
</style>
