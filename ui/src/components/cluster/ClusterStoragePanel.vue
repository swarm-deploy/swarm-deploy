<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import { fetchStorageOverview, fetchVolumes, volumeStatuses, type StorageOverview, type VolumeSummary } from "../../api/storage";
import { enumLabel, t } from "../../i18n";
import { formatBytes } from "../../utils/format";
import AppFilterPanel from "../common/AppFilterPanel.vue";
import AppPanel from "../common/AppPanel.vue";
import AppSelect from "../common/AppSelect.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import VolumeTable from "./VolumeTable.vue";
import "./storage.css";
import { forecast, nodeLink, percent, snapshot } from "./storage";

const overview = ref<StorageOverview>();
const failed = ref(false);
const volumes = ref<VolumeSummary[]>();
const listFailed = ref(false);
const filters = reactive({ node_id: "", stack_name: "", service_name: "", status: "" });
const nodes = computed(() => overview.value?.nodes ?? []);
const hasDisks = computed(() => nodes.value.some(node => node.filesystems_state && !node.filesystems_state.stale));
const hasVolumes = computed(() => nodes.value.some(node => node.volumes_state && !node.volumes_state.stale));
const incomplete = computed(() => nodes.value.some(node => node.capacity_incomplete && node.filesystems_state && !node.filesystems_state.stale));
const nodeOptions = computed(() => [
  { value: "", label: t("storage.allNodes") },
  ...nodes.value.map(node => ({ value: node.node_id, label: node.hostname || node.node_id, description: node.node_id })),
]);
const statusOptions = computed(() => [
  { value: "", label: t("storage.allStatuses") },
  ...volumeStatuses.map(value => ({ value, label: enumLabel("storage.status", value) })),
]);

function measured(bytes: number, known: number, count: number) {
  if (!hasVolumes.value) return t("common.noData");
  return t("storage.measured", { size: known || !count ? formatBytes(bytes) : t("storage.unknown"), known, count });
}

onMounted(async () => {
  try {
    overview.value = await fetchStorageOverview();
  } catch {
    failed.value = true;
  }
});

watch([overview, filters], ([data], _, cleanup) => {
  if (!data) return;
  const controller = new AbortController();
  listFailed.value = false;
  volumes.value = undefined;
  const delay = setTimeout(async () => {
    try {
      const result = await fetchVolumes(filters, controller.signal);
      if (!controller.signal.aborted) volumes.value = result.volumes;
    } catch {
      if (!controller.signal.aborted) listFailed.value = true;
    }
  }, filters.stack_name || filters.service_name ? 250 : 0);
  cleanup(() => { clearTimeout(delay); controller.abort(); });
});
</script>

<template>
  <AppTableEmpty v-if="failed" role="alert" :message="t('storage.unavailable')" />
  <AppTableEmpty v-else-if="!overview" role="status" :message="t('common.loading')" />
  <div v-else class="storage-overview">
    <AppPanel tag="section">
      <dl>
        <div><dt>{{ t('storage.used') }}</dt><dd>{{ hasDisks && !(incomplete && !overview.total_disk_bytes) ? formatBytes(overview.used_disk_bytes) : t('common.noData') }}</dd></div>
        <div><dt>{{ t('storage.available') }}</dt><dd>{{ hasDisks && !(incomplete && !overview.total_disk_bytes) ? formatBytes(overview.available_disk_bytes) : t('common.noData') }}</dd></div>
        <div><dt>{{ t('storage.volumes') }}</dt><dd>{{ measured(overview.total_volumes_bytes, overview.measured_volumes_count, overview.total_volumes_count) }}</dd></div>
        <div><dt>{{ t('storage.status.UNUSED') }}</dt><dd>{{ measured(overview.unused_bytes, overview.measured_unused_volumes_count, overview.unused_volumes_count) }}</dd></div>
      </dl>
      <p>{{ t('storage.coverage', { fs: overview.fresh_filesystems_nodes, volumes: overview.fresh_volumes_nodes, total: overview.expected_nodes }) }}</p>
      <p v-if="incomplete" role="status">{{ t('storage.sharedPool') }}</p>
    </AppPanel>
    <AppTable v-if="nodes.length" wrap-class="storage-table" :aria-label="t('cluster.nodes')">
      <template #head>
        <tr>
          <th>{{ t('storage.node') }}</th>
          <th>{{ t('storage.available') }}</th>
          <th>{{ t('storage.maxUsage') }}</th>
          <th>{{ t('storage.forecast') }}</th>
          <th>{{ t('storage.knownUnused') }}</th>
          <th>{{ t('storage.filesystems') }}</th>
          <th>{{ t('storage.volumes') }}</th>
        </tr>
      </template>
      <tr v-for="node in nodes" :key="node.node_id">
        <td class="storage-wide storage-node">
          <RouterLink class="service-inline-link" v-if="node.expected" :to="nodeLink(node.node_id)">{{ node.hostname || node.node_id }}</RouterLink>
          <template v-else>{{ node.node_id }} · {{ t('storage.departed') }}</template>
          <small v-if="node.has_read_only_fs"><AppStatusBadge variant="warning">{{ t('storage.ro') }}</AppStatusBadge></small>
        </td>
        <td :data-label="t('storage.available')">{{ node.filesystems_state && !node.filesystems_state.stale && !(node.capacity_incomplete && !node.total_disk_bytes) ? formatBytes(node.available_disk_bytes) : t('common.noData') }}
          <small v-if="node.capacity_incomplete">{{ t('storage.partial') }}</small>
        </td>
        <td :data-label="t('storage.maxUsage')">{{ percent(node.max_fs_usage_percent) }}</td>
        <td :data-label="t('storage.forecast')">{{ forecast(node.min_days_to_full) }}</td>
        <td :data-label="t('storage.knownUnused')">{{ node.volumes_state && !node.volumes_state.stale ? formatBytes(node.unused_bytes) : t('common.noData') }}</td>
        <td :data-label="t('storage.filesystems')">{{ snapshot(node.filesystems_state) }}</td>
        <td :data-label="t('storage.volumes')">{{ snapshot(node.volumes_state) }}</td>
      </tr>
    </AppTable>
    <AppTableEmpty v-else />
    <section>
      <h3>{{ t('storage.volumes') }}</h3>
      <AppFilterPanel panel-id="storage-filters" :active-count="Object.values(filters).filter(Boolean).length" :columns="4">
        <AppSelect v-model="filters.node_id" :label="t('storage.node')" :options="nodeOptions" searchable descriptive />
        <input v-model="filters.stack_name" type="search" :aria-label="t('common.stack')" :placeholder="t('common.stack')" />
        <input v-model="filters.service_name" type="search" :aria-label="t('common.service')" :placeholder="t('storage.serviceName')" />
        <AppSelect v-model="filters.status" :label="t('common.status')" :options="statusOptions" />
      </AppFilterPanel>
      <AppTableEmpty v-if="listFailed" role="alert" :message="t('storage.unavailable')" />
      <AppTableEmpty v-else-if="!volumes" role="status" :message="t('common.loading')" />
      <VolumeTable v-else :volumes="volumes" :nodes="nodes" />
    </section>
  </div>
</template>

<style scoped>
.storage-overview { display: grid; gap: 16px; grid-template-columns: minmax(0, 1fr); }
dl { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr)); gap: 12px; margin: 0; padding: 14px; }
dt, p { font-size: .82rem; color: var(--muted); }
dd { margin: 4px 0 0; font-weight: 600; font-variant-numeric: tabular-nums; }
p { margin: 0; padding: 0 14px 12px; }
small { display: block; margin-top: 4px; }
h3 { margin: 0 0 10px; font-size: 1rem; }
input { font: inherit; font-size: .85rem; min-width: 0; padding: 9px; color: var(--text); border: 1px solid var(--border-default); border-radius: 6px; background: var(--surface-control); }
</style>
