<script setup lang="ts">
import { computed, ref, useId, watch } from "vue";
import { fetchCronRunArtifacts, type CronFieldFilter, type CronRunDetails } from "../../api/cron";
import { t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppCopyButton from "../common/AppCopyButton.vue";
import AppPagination from "../common/AppPagination.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronErrorNotice from "./CronErrorNotice.vue";
import CronFieldFilterInputs from "./CronFieldFilter.vue";
import { fieldFilterError } from "./cronPresentation";

const props = defineProps<{ runID: string; details: CronRunDetails }>();
const draft = ref<CronFieldFilter>({});
const applied = ref<CronFieldFilter>({});
const filterError = ref("");
const expanded = ref(new Set<string>());
const tableID = useId();
const hasArtifacts = computed(() => (
  props.details.artifacts.length > 0 || Boolean(props.details.artifacts_next_cursor) || applied.value.field_name !== undefined
));
const snapshotFields = computed(() => [...new Set([
  ...(props.details.run?.spec_summary?.output_fields ?? []),
  ...props.details.tasks.flatMap((task) => task.rules?.output_fields ?? []),
  ...props.details.artifacts.flatMap((artifact) => Object.keys(artifact.fields)),
])]);

function toggle(id: string) {
  if (expanded.value.has(id)) expanded.value.delete(id);
  else expanded.value.add(id);
}

function apply() {
  filterError.value = fieldFilterError(draft.value);
  if (!filterError.value) applied.value = { ...draft.value };
}

function clear() {
  filterError.value = "";
  draft.value = {};
  applied.value = {};
}

async function loadPage(query: CronFieldFilter, cursor?: string) {
  if (!cursor && query.field_name === undefined) {
    return { items: props.details.artifacts, nextCursor: props.details.artifacts_next_cursor, metadata: snapshotFields.value };
  }
  const page = await fetchCronRunArtifacts(props.runID, { ...query, cursor });
  const metadata = [...new Set([...snapshotFields.value, ...page.output_fields, ...page.artifacts.flatMap((item) => Object.keys(item.fields))])];
  return { items: page.artifacts, nextCursor: page.next_cursor, metadata };
}

watch(applied, () => { expanded.value = new Set(); });
</script>

<template>
  <form v-if="hasArtifacts" class="cron-artifact-filters" @submit.prevent="apply">
    <CronFieldFilterInputs v-model="draft" :suggestions="snapshotFields" />
    <div class="cron-actions cron-filter-actions">
      <AppButton type="submit" compact>{{ t('cron.applyFilters') }}</AppButton>
      <AppButton v-if="draft.field_name || draft.field_value !== undefined || applied.field_name" compact variant="secondary" @click="clear">
        {{ t('cron.clearFilters') }}
      </AppButton>
      <span v-if="filterError" class="cron-error-text" role="alert">{{ filterError }}</span>
    </div>
  </form>
  <AppPagination :query="applied" :label="t('cron.artifactPagination')" :load-page="loadPage" hide-when-empty>
    <template #default="{ items, loading, error, errorCause, metadata, retry }">
      <AppTableEmpty v-if="loading" role="status" :message="t('common.loading')" />
      <CronErrorNotice v-else-if="error" :error="errorCause" :retry="retry" :last-reconcile="details.last_reconcile_at" />
      <AppTable v-else-if="items.length" :aria-label="t('cron.artifacts')" min-width="540px" table-class="cron-table">
        <template #head>
          <tr>
            <th scope="col"><span class="sr-only">{{ t('cron.actions') }}</span></th>
            <th scope="col">{{ t('common.time') }}</th>
            <th scope="col">{{ t('cron.stream') }}</th>
            <th v-for="name in metadata" :key="name" scope="col">{{ name }}</th>
          </tr>
        </template>
        <template v-for="artifact in items" :key="artifact.artifact_id">
          <tr>
            <td class="app-table-cell--narrow">
              <AppButton
                variant="secondary" compact :aria-expanded="expanded.has(artifact.artifact_id)"
                :aria-controls="expanded.has(artifact.artifact_id) ? `${tableID}-${artifact.artifact_id}` : undefined"
                @click="toggle(artifact.artifact_id)"
              >{{ expanded.has(artifact.artifact_id) ? t('cron.hideArtifact') : t('cron.showArtifact') }}</AppButton>
            </td>
            <td><time :datetime="artifact.observed_at">{{ formatDate(artifact.observed_at) }}</time></td>
            <td>{{ artifact.stream }}</td>
            <td v-for="name in metadata" :key="name">
              <template v-if="Object.hasOwn(artifact.fields, name)">
                {{ artifact.fields[name].value === '' ? t('cron.emptyString') : artifact.fields[name].value }}
              </template>
              <template v-else>{{ t('common.notApplicable') }}</template>
            </td>
          </tr>
          <tr v-if="expanded.has(artifact.artifact_id)" :id="`${tableID}-${artifact.artifact_id}`">
            <td :colspan="(metadata ?? []).length + 3">
              <dl class="cron-metadata">
                <div><dt>{{ t('cron.observedAt') }}</dt><dd>{{ formatDate(artifact.observed_at) }}</dd></div>
                <div><dt>{{ t('cron.taskID') }}</dt><dd><code>{{ artifact.task_id }}</code></dd></div>
                <div><dt>{{ t('cron.stream') }}</dt><dd>{{ artifact.stream }}</dd></div>
              </dl>
              <div class="cron-actions">
                <strong>{{ t('cron.sanitizedSource') }}</strong>
                <AppCopyButton :value="artifact.sanitized_source" :label="t('cron.copySanitizedSource')" />
              </div>
              <pre class="cron-source">{{ artifact.sanitized_source }}</pre>
            </td>
          </tr>
        </template>
      </AppTable>
      <AppTableEmpty v-else :message="t('cron.noArtifacts')" />
    </template>
  </AppPagination>
</template>

<style scoped>
.cron-artifact-filters {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(150px, 100%), 1fr));
  gap: 8px;
}
</style>
