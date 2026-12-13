<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { fetchCronRunArtifacts, type CronArtifact } from "../../api/cron";
import { t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronErrorNotice from "./CronErrorNotice.vue";

const props = defineProps<{ runID: string; summaryFields?: string[] }>();
const artifacts = ref<CronArtifact[]>([]);
const outputFields = ref<string[]>([]);
const cursor = ref<string>();
const loading = ref(false);
const error = ref<unknown>();
let generation = 0;

const fields = computed(() => [...new Set([
  ...(props.summaryFields ?? []),
  ...outputFields.value,
  ...artifacts.value.flatMap((artifact) => Object.keys(artifact.fields)),
])]);

async function loadRemaining() {
  const currentGeneration = generation;
  loading.value = true;
  error.value = undefined;
  try {
    do {
      const page = await fetchCronRunArtifacts(props.runID, { cursor: cursor.value });
      if (currentGeneration !== generation) return;
      artifacts.value.push(...page.artifacts);
      outputFields.value.push(...page.output_fields);
      cursor.value = page.next_cursor || undefined;
    } while (cursor.value);
  } catch (failure) {
    if (currentGeneration === generation) error.value = failure;
  } finally {
    if (currentGeneration === generation) loading.value = false;
  }
}

watch(() => props.runID, () => {
  generation++;
  artifacts.value = [];
  outputFields.value = [];
  cursor.value = undefined;
  void loadRemaining();
}, { immediate: true });
onBeforeUnmount(() => { generation++; });
</script>

<template>
  <AppTable v-if="artifacts.length" :aria-label="t('cron.artifacts')" table-class="cron-table cron-artifacts-table">
    <template #head>
      <tr>
        <th class="cron-artifacts-desktop-cell" scope="col">{{ t('common.time') }}</th>
        <th v-for="name in fields" :key="name" class="cron-artifacts-desktop-cell" scope="col">{{ name }}</th>
        <th class="cron-artifacts-mobile-cell" scope="col">{{ t('cron.artifacts') }}</th>
      </tr>
    </template>
    <tr v-for="artifact in artifacts" :key="artifact.artifact_id">
      <td class="cron-artifacts-desktop-cell"><time :datetime="artifact.observed_at">{{ formatDate(artifact.observed_at) }}</time></td>
      <td v-for="name in fields" :key="name" class="cron-artifacts-desktop-cell">
        <template v-if="Object.hasOwn(artifact.fields, name)">
          {{ artifact.fields[name].value === '' ? t('cron.emptyString') : artifact.fields[name].value }}
        </template>
        <template v-else>{{ t('common.notApplicable') }}</template>
      </td>
      <td class="cron-artifacts-mobile-cell">
        <div class="cron-artifacts-mobile-summary">
          <time :datetime="artifact.observed_at">{{ formatDate(artifact.observed_at) }}</time>
          <dl class="cron-artifacts-mobile-details">
            <div v-for="name in fields" :key="name">
              <dt>{{ name }}</dt>
              <dd>{{ Object.hasOwn(artifact.fields, name) ? (artifact.fields[name].value === '' ? t('cron.emptyString') : artifact.fields[name].value) : t('common.notApplicable') }}</dd>
            </div>
          </dl>
        </div>
      </td>
    </tr>
  </AppTable>
  <AppTableEmpty v-if="loading" role="status" :message="t('common.loading')" />
  <CronErrorNotice v-else-if="error" :error="error" :retry="loadRemaining" />
  <AppTableEmpty v-else-if="!artifacts.length" :message="t('cron.noArtifacts')" />
</template>
