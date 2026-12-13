<script setup lang="ts">
import { computed } from "vue";
import { fetchCronRunArtifacts, type CronFieldFilter, type CronRunDetails } from "../../api/cron";
import { t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppPagination from "../common/AppPagination.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronErrorNotice from "./CronErrorNotice.vue";

const props = defineProps<{ runID: string; details: CronRunDetails }>();
const query: CronFieldFilter = {};
const snapshotFields = computed(() => [...new Set([
  ...(props.details.run?.spec_summary?.output_fields ?? []),
  ...props.details.tasks.flatMap((task) => task.rules?.output_fields ?? []),
  ...props.details.artifacts.flatMap((artifact) => Object.keys(artifact.fields)),
])]);

async function loadPage(query: CronFieldFilter, cursor?: string) {
  if (!cursor) {
    return { items: props.details.artifacts, nextCursor: props.details.artifacts_next_cursor, metadata: snapshotFields.value };
  }
  const page = await fetchCronRunArtifacts(props.runID, { ...query, cursor });
  const metadata = [...new Set([...snapshotFields.value, ...page.output_fields, ...page.artifacts.flatMap((item) => Object.keys(item.fields))])];
  return { items: page.artifacts, nextCursor: page.next_cursor, metadata };
}
</script>

<template>
  <AppPagination :query="query" :label="t('cron.artifactPagination')" :load-page="loadPage" hide-when-empty>
    <template #default="{ items, loading, error, errorCause, metadata, retry }">
      <AppTableEmpty v-if="loading" role="status" :message="t('common.loading')" />
      <CronErrorNotice v-else-if="error" :error="errorCause" :retry="retry" :last-reconcile="details.last_reconcile_at" />
      <AppTable v-else-if="items.length" :aria-label="t('cron.artifacts')" min-width="540px" table-class="cron-table">
        <template #head>
          <tr>
            <th scope="col">{{ t('common.time') }}</th>
            <th scope="col">{{ t('cron.stream') }}</th>
            <th v-for="name in metadata" :key="name" scope="col">{{ name }}</th>
          </tr>
        </template>
        <tr v-for="artifact in items" :key="artifact.artifact_id">
            <td><time :datetime="artifact.observed_at">{{ formatDate(artifact.observed_at) }}</time></td>
            <td>{{ artifact.stream }}</td>
            <td v-for="name in metadata" :key="name">
              <template v-if="Object.hasOwn(artifact.fields, name)">
                {{ artifact.fields[name].value === '' ? t('cron.emptyString') : artifact.fields[name].value }}
              </template>
              <template v-else>{{ t('common.notApplicable') }}</template>
            </td>
        </tr>
      </AppTable>
      <AppTableEmpty v-else :message="t('cron.noArtifacts')" />
    </template>
  </AppPagination>
</template>
