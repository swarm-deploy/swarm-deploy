<script setup lang="ts">
import { ref, watch } from "vue";
import { fetchNodeTopConsumers, type ConsumerSort, type NodeTopConsumers } from "../../api/resourceProfiles";
import { formatNumber, t } from "../../i18n";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";

const props = defineProps<{ nodeId: string }>();
const expanded = ref(false);
const sortBy = ref<ConsumerSort>("mem_max");
const result = ref<NodeTopConsumers | null>(null);
const loading = ref(false);
const failed = ref(false);

watch([expanded, () => props.nodeId, sortBy], async ([open, node, sort], _, onCleanup) => {
  let current = true;
  onCleanup(() => { current = false; });
  if (!open) return;
  loading.value = true;
  failed.value = false;
  result.value = null;
  try {
    const data = await fetchNodeTopConsumers(node, "1h", 10, sort);
    if (current) result.value = data;
  } catch {
    if (current) failed.value = true;
  } finally {
    if (current) loading.value = false;
  }
}, { immediate: true });

function number(value: number) {
  return formatNumber(value, { maximumFractionDigits: 2 });
}
</script>

<template>
  <details class="node-consumers" @toggle="expanded = ($event.target as HTMLDetailsElement).open">
    <summary>{{ t('resourceProfiles.topConsumers') }} · 1h</summary>
    <div v-if="expanded" class="node-consumers-content">
      <label class="node-consumer-sort">
        {{ t('resourceProfiles.sortBy') }}
        <select v-model="sortBy" :aria-label="t('resourceProfiles.sortBy')">
          <option value="mem_max">RAM</option>
          <option value="cpu_max">CPU</option>
          <option value="oom_kills">OOM</option>
        </select>
      </label>
      <AppTableEmpty v-if="loading" :message="t('common.loading')" role="status" />
      <AppTableEmpty v-else-if="failed" :message="t('resourceProfiles.unavailable')" role="status" />
      <AppTableEmpty v-else-if="!result?.containers.length" :message="t('resourceProfiles.noData')" />
      <AppTable v-else :aria-label="t('resourceProfiles.topConsumers')" min-width="460px">
        <template #head>
          <tr>
            <th scope="col">{{ t('resourceProfiles.workload') }}</th>
            <th scope="col">{{ t('common.type') }}</th>
            <th scope="col">CPU max</th>
            <th scope="col">RAM max (MiB)</th>
            <th scope="col">OOM</th>
          </tr>
        </template>
        <tr v-for="item in result.containers" :key="item.container.container_id">
          <td :title="item.container.container_id">{{ item.container.workload_name }}</td>
          <td>{{ item.container.kind }}</td>
          <td>{{ number(item.cpu_max) }}</td>
          <td>{{ number(item.mem_max_mb) }}</td>
          <td>{{ item.oom_kills }}</td>
        </tr>
      </AppTable>
    </div>
  </details>
</template>

<style scoped>
.node-consumers { margin-top: 12px; border-top: 1px solid var(--border-default); padding-top: 10px; min-width: 0; }
.node-consumers summary { cursor: pointer; font-weight: 600; }
.node-consumers-content { margin-top: 10px; min-width: 0; }
.node-consumer-sort { display: flex; align-items: center; gap: 8px; margin-bottom: 8px; }
.node-consumer-sort select { padding: 4px 8px; }
.node-consumers td:first-child { overflow-wrap: anywhere; }
.node-consumers td:nth-child(2) { white-space: nowrap; }
</style>
