<script setup lang="ts">
import { computed, ref } from "vue";
import { fetchCronRunArtifacts, type CronArtifact } from "../../api/cron";
import { t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import CronErrorNotice from "./CronErrorNotice.vue";

const props = defineProps<{ runID: string; initialArtifacts: CronArtifact[]; initialCursor: string }>();
const artifacts = ref([...props.initialArtifacts]);
const outputFields = ref<string[]>([]);
const cursor = ref(props.initialCursor);
const loading = ref(false);
const error = ref<unknown>();

const fields = computed(() => [...new Set([
  ...outputFields.value,
  ...artifacts.value.flatMap((artifact) => Object.keys(artifact.fields)),
])]);

async function loadNextPage() {
  if (!cursor.value || loading.value) return;
  loading.value = true;
  error.value = undefined;
  try {
    const page = await fetchCronRunArtifacts(props.runID, cursor.value);
    artifacts.value.push(...page.artifacts);
    outputFields.value.push(...page.output_fields);
    cursor.value = page.next_cursor;
  } catch (failure) {
    error.value = failure;
  } finally {
    loading.value = false;
  }
}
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
          {{ artifact.fields[name] === '' ? t('cron.emptyString') : artifact.fields[name] }}
        </template>
        <template v-else>{{ t('common.notApplicable') }}</template>
      </td>
      <td class="cron-artifacts-mobile-cell">
        <div class="cron-artifacts-mobile-summary">
          <time :datetime="artifact.observed_at">{{ formatDate(artifact.observed_at) }}</time>
          <dl class="cron-artifacts-mobile-details">
            <div v-for="name in fields" :key="name">
              <dt>{{ name }}</dt>
              <dd>{{ Object.hasOwn(artifact.fields, name) ? (artifact.fields[name] === '' ? t('cron.emptyString') : artifact.fields[name]) : t('common.notApplicable') }}</dd>
            </div>
          </dl>
        </div>
      </td>
    </tr>
  </AppTable>
  <AppTableEmpty v-if="loading" role="status" :message="t('common.loading')" />
  <CronErrorNotice v-else-if="error" :error="error" :retry="loadNextPage" />
  <AppButton v-else-if="cursor" compact variant="secondary" @click="loadNextPage">
    {{ t('cron.loadMoreArtifacts') }}
  </AppButton>
  <AppTableEmpty v-else-if="!artifacts.length" :message="t('cron.noArtifacts')" />
</template>
