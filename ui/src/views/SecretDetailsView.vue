<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";

import { ApiError } from "../api/client";
import { fetchSecretByName } from "../api/secrets";
import type { SecretDetailsResponse } from "../api/types";
import AppButton from "../components/common/AppButton.vue";
import AppCopyButton from "../components/common/AppCopyButton.vue";
import AppModal from "../components/common/AppModal.vue";
import AppPanel from "../components/common/AppPanel.vue";
import AppTable from "../components/common/AppTable.vue";
import AppTableEmpty from "../components/common/AppTableEmpty.vue";
import DeploymentIcon from "../components/overview/DeploymentIcon.vue";
import { t } from "../i18n";
import { formatDate } from "../utils/format";

const route = useRoute();
const secretName = computed(() => String(route.params.secret ?? ""));
const secret = ref<SecretDetailsResponse | null>(null);
const loading = ref(true);
const unavailable = ref(false);
const error = ref("");
const labelsModalOpen = ref(false);

const secretDescription = computed(() => secret.value?.labels?.description ?? "");

const secretLabels = computed(() => {
  const labels = secret.value?.labels;
  if (!labels || typeof labels !== "object") return [];

  return Object.entries(labels)
    .filter(([key]) => key !== "description")
    .sort(([left], [right]) => left.localeCompare(right));
});

const labelPreview = computed(() => secretLabels.value.at(-1));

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
  labelsModalOpen.value = false;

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
  <section class="services-page service-details-page secret-details-page">
    <header class="secret-heading">
      <DeploymentIcon name="secret" class="secret-heading-icon" />
      <div class="secret-heading-content">
        <RouterLink :to="{ name: 'secrets' }" class="service-inline-link">{{ t('common.secrets') }}</RouterLink>
        <h2>{{ secret?.name || secretName || t('secrets.details') }}</h2>
      </div>
    </header>

    <AppTableEmpty v-if="loading" :message="t('secrets.loadingDetails')" />
    <AppTableEmpty v-else-if="unavailable" role="alert">
      {{ t('secrets.notFound', { secret: secretName }) }}
    </AppTableEmpty>
    <AppTableEmpty v-else-if="error" role="alert">
      {{ t('secrets.detailsError', { error }) }}
    </AppTableEmpty>

    <template v-else-if="secret">
      <AppPanel tag="section" class="secret-section secret-metadata" :aria-label="t('secrets.summary')">
        <AppTable summary fixed :aria-label="t('secrets.summary')">
          <template #colgroup><colgroup><col class="secret-metadata-label" /><col /></colgroup></template>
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
              <div v-if="labelPreview" class="secret-labels-preview">
                <code class="secret-label-token" :title="labelPreview.join('=')">{{ labelPreview[0] }}<span>={{ labelPreview[1] }}</span></code>
                <AppButton variant="secondary" compact class="secret-labels-show" aria-haspopup="dialog" @click="labelsModalOpen = true">{{ t('service.showAll') }}</AppButton>
              </div>
              <span v-else class="meta">{{ t('common.noLabels') }}</span>
            </td>
          </tr>
        </AppTable>
      </AppPanel>

      <AppPanel tag="section" class="secret-section secret-services" aria-labelledby="secret-services-title">
        <template #header><h3 id="secret-services-title">{{ t('secrets.usedByServices') }}</h3></template>
        <AppTableEmpty v-if="!usedByServices.length" :message="t('secrets.unused')" />
        <AppTable v-else class="secret-services-table" min-width="520px" :aria-label="t('secrets.usedByServices')">
          <template #head><tr><th scope="col">{{ t('common.service') }}</th><th scope="col">{{ t('common.stack') }}</th><th scope="col">{{ t('secrets.path') }}</th></tr></template>
          <tr v-for="usage in usedByServices" :key="`${usage.stack}/${usage.service}/${usage.target || ''}`">
            <td class="secret-service-name"><RouterLink class="service-inline-link" :to="{ name: 'service-details', params: { stack: usage.stack, service: usage.service } }">{{ usage.service }}</RouterLink></td>
            <td class="secret-service-stack"><RouterLink class="service-inline-link" :to="{ name: 'stack-details', params: { stack: usage.stack } }">{{ usage.stack }}</RouterLink></td>
            <td class="secret-service-target"><code>{{ usage.target || t('common.notApplicable') }}</code></td>
          </tr>
        </AppTable>
      </AppPanel>
    </template>

    <AppModal
      :open="labelsModalOpen"
      labelledby="secret-labels-title"
      keep-mounted
      card-class="secret-labels-modal-card"
      @close="labelsModalOpen = false"
    >
      <template #title><h2 id="secret-labels-title">{{ t('common.labels') }}</h2></template>
      <div class="modal-body secret-labels-modal-body">
        <section class="secret-labels-group">
          <header class="secret-labels-group-header"><h3>{{ t('service.custom') }}</h3></header>
          <dl class="secret-labels-list">
            <div v-for="[key, value] in secretLabels" :key="key" class="secret-labels-list-item">
              <dt>{{ key }}</dt>
              <dd>
                <span>{{ value }}</span>
                <AppCopyButton
                  :value="`${key}=${value}`"
                  :label="t('service.copyLabel', { name: key })"
                  :copied-label="t('common.labelCopied')"
                  color="var(--muted)"
                />
              </dd>
            </div>
          </dl>
        </section>
      </div>
    </AppModal>
  </section>
</template>

<style scoped>
.secret-details-page { container: service-details-page / inline-size; gap: 20px; }
.secret-heading { display: grid; grid-template-columns: auto minmax(0, 1fr); align-items: center; gap: 12px; min-width: 0; }
.secret-heading-icon { box-sizing: content-box; width: 24px; height: 24px; padding: 10px; border-radius: 8px; color: var(--muted); background: var(--surface-muted); }
.secret-heading-content { min-width: 0; }
.secret-heading h2 { margin: 0; font-size: clamp(1.3rem, 3vw, 1.85rem); overflow-wrap: anywhere; }
.secret-section { min-width: 0; border: 0; background: transparent; box-shadow: none; }
.secret-section h3 { margin: 0 0 8px; color: var(--text); font-size: 1rem; }
.secret-section :deep(.app-table-wrap) { border-radius: 0; border: 0; border-block-start: 1px solid var(--border-subtle); background: transparent; }
.secret-section :deep(.app-table th), .secret-section :deep(.app-table td) { padding: 8px 6px; font-size: .8rem; overflow-wrap: anywhere; }
.secret-section :deep(.app-table th:first-child), .secret-section :deep(.app-table td:first-child) { padding-inline-start: 0; }
.secret-section :deep(.app-table th:last-child), .secret-section :deep(.app-table td:last-child) { padding-inline-end: 0; }
.secret-section :deep(.app-table--summary tbody th), .secret-section :deep(.app-table--summary tbody td) { padding-block: 8px; vertical-align: middle; font-size: .84rem; }
.secret-section :deep(.app-table tr:last-child > *) { border-bottom: 1px solid var(--border-subtle); }
.secret-metadata-label { width: 145px; }
.secret-labels-preview { display: flex; align-items: center; justify-content: space-between; min-width: 0; gap: 4px; }
.secret-label-token { min-width: 0; padding: 3px 5px; border-radius: 6px; background: var(--surface-muted); color: var(--text); font-size: .72rem; font-family: inherit; text-overflow: ellipsis; overflow: hidden; white-space: nowrap; }
.secret-labels-show { flex: none; padding: 3px 6px; font-size: .71rem; white-space: nowrap; }
.secret-services-table :deep(.app-table th:nth-child(1)) { width: 40%; }
.secret-services-table :deep(.app-table th:nth-child(2)) { width: 25%; }
.secret-service-name .service-inline-link { font-weight: 600; }
.secret-service-target code { white-space: normal; overflow-wrap: anywhere; }
.secret-labels-modal-body { gap: 14px; }
.secret-labels-group-header { min-height: 25px; padding: 0 2px 5px; border-bottom: 1px solid var(--border-subtle); color: var(--muted); font-size: .6875rem; font-weight: 700; letter-spacing: .055em; text-transform: uppercase; }
.secret-labels-group-header h3 { margin: 0; font-size: inherit; }
.secret-labels-list { margin: 0; }
.secret-labels-list-item, .secret-labels-list-item dd { display: grid; align-items: center; gap: 8px; min-width: 0; }
.secret-labels-list-item { grid-template-columns: minmax(0, 34%) minmax(0, 1fr); min-height: 36px; padding-block: 3px; border-bottom: 1px solid var(--border-subtle); font-size: .75rem; overflow-wrap: anywhere; }
.secret-labels-list-item dt, .secret-labels-list-item dd > span { white-space: pre-wrap; }
.secret-labels-list-item dt { color: var(--muted); }
.secret-labels-list-item dd { grid-template-columns: minmax(0, 1fr) 28px; margin: 0; }

@media (max-width: 650px) {
  .secret-labels-list-item { position: relative; grid-template-columns: minmax(0, 1fr); align-content: center; gap: 3px; min-height: 53px; padding: 7px 36px 7px 0; }
  .secret-labels-list-item dd { display: block; }
  .secret-labels-list-item :deep(.app-copy-button) { position: absolute; inset: 50% 0 auto auto; translate: 0 -50%; }
}

@container service-details-page (max-width: 680px) {
  .secret-details-page { gap: 16px; }
  .secret-heading { grid-template-columns: minmax(0, 1fr); }
  .secret-heading-icon { display: none; }
  .secret-metadata-label { width: clamp(94px, 35%, 126px); }
  .secret-services-table :deep(.app-table) { display: block; width: 100%; min-width: 0 !important; table-layout: auto; }
  .secret-services-table :deep(thead) { display: none; }
  .secret-services-table :deep(tbody) { display: block; width: 100%; }
  .secret-services-table :deep(tr) { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 4px 12px; padding: 10px 0; }
  .secret-services-table :deep(.app-table td) { max-width: none; padding: 0; border: 0; overflow: visible; }
  .secret-services-table :deep(tr + tr) { border-top: 1px solid var(--border-subtle); }
  .secret-services-table :deep(.app-table tr:last-child) { border-bottom: 1px solid var(--border-subtle); }
  .secret-services-table :deep(.app-table tr:last-child > *) { border-bottom: 0; }
  .secret-service-name { grid-column: 1; grid-row: 1; }
  .secret-service-stack { grid-column: 1; grid-row: 2; color: var(--muted); font-size: .74rem; }
  .secret-service-target { grid-column: 2; grid-row: 1 / span 2; align-self: end; max-width: min(50vw, 260px); color: var(--muted); font-size: .74rem; text-align: right; }
}

@container service-details-page (max-width: 490px) {
  .secret-label-token span { display: none; }
  .secret-label-token { padding-inline: 3px; }
}
</style>
