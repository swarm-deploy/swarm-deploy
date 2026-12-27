<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { fetchStorageNode, type NodeStorage } from "../../api/storage";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatBytes } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppPanel from "../common/AppPanel.vue";
import AppSelect from "../common/AppSelect.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import VolumeTable from "./VolumeTable.vue";
import "./storage.css";
import { forecast, growth, percent, snapshot } from "./storage";

const props = defineProps<{ nodeId: string }>();
const detail = ref<NodeStorage>();
const failed = ref(false);
const mount = ref("");
const sharedSnapshot = computed(() => {
  const fs = detail.value?.filesystems_state;
  const volumes = detail.value?.volumes_state;
  return fs && volumes && !fs.stale && !volumes.stale && fs.collected_at === volumes.collected_at;
});
const filesystemOptions = computed(() => {
  const paths = new Set(detail.value?.filesystems.map(fs => fs.current.mount_point));
  for (const volume of detail.value?.volumes ?? []) paths.add(volume.fs_mount_point || "");
  return [
    { value: "", label: t("storage.allFilesystems") },
    ...Array.from(paths, path => ({ value: path || "unbound", label: path || t("storage.unbound") })),
  ];
});
const volumes = computed(() => (detail.value?.volumes ?? []).filter(volume =>
  !mount.value || (volume.fs_mount_point || "unbound") === mount.value));

async function load() {
  failed.value = false;
  try {
    detail.value = await fetchStorageNode(props.nodeId);
  } catch {
    failed.value = true;
  }
}
onMounted(load);
</script>

<template>
  <AppTableEmpty v-if="failed" role="alert">
    {{ t('storage.unavailable') }}
    <AppButton compact variant="secondary" @click="load">{{ t('common.retry') }}</AppButton>
  </AppTableEmpty>
  <AppTableEmpty v-else-if="!detail" role="status" :message="t('common.loading')" />
  <AppTableEmpty v-else-if="!detail.filesystems_state && !detail.volumes_state" />
  <div v-else class="storage-detail">
    <p v-if="sharedSnapshot" class="shared-snapshot">{{ snapshot(detail.filesystems_state) }}</p>
    <AppPanel tag="section" class="detail-section">
      <template #header>
        <h3>{{ t('storage.filesystems') }}</h3>
        <p v-if="!sharedSnapshot">{{ snapshot(detail.filesystems_state) }}</p>
      </template>
      <AppTableEmpty v-if="!detail.filesystems.length" :message="detail.filesystems_state ? t('storage.noFilesystems') : t('common.noData')" />
      <AppTable v-else wrap-class="storage-table" :aria-label="t('storage.filesystems')">
        <template #head>
          <tr>
            <th>{{ t('storage.filesystem') }}</th>
            <th>{{ t('storage.used') }}</th>
            <th>{{ t('storage.available') }}</th>
            <th>{{ t('storage.forecast') }}</th>
            <th>{{ t('storage.details') }}</th>
          </tr>
        </template>
        <tr v-for="fs in detail.filesystems" :key="fs.current.mount_point">
          <td class="storage-wide">
            <button type="button" class="storage-link" :aria-pressed="mount === fs.current.mount_point"
              @click="mount = mount === fs.current.mount_point ? '' : fs.current.mount_point">
              <span>{{ fs.current.mount_point }}</span>
            </button>
            <small>{{ fs.current.device }} · {{ fs.current.fs_type }} ·
              <AppStatusBadge v-if="fs.current.read_only" variant="warning">{{ t('storage.ro') }}</AppStatusBadge>
              <template v-else>{{ t('storage.rw') }}</template>
            </small>
          </td>
          <td class="storage-wide" :data-label="t('storage.used')">
            {{ formatBytes(fs.current.used_bytes) }} / {{ formatBytes(fs.current.total_bytes) }}
            <template v-if="fs.usage_percent != null">
              · {{ percent(fs.usage_percent) }}
              <meter min="0" max="100" :value="fs.usage_percent" :aria-label="t('storage.used')" />
            </template>
          </td>
          <td :data-label="t('storage.available')">{{ formatBytes(fs.current.available_bytes) }}</td>
          <td :data-label="t('storage.forecast')">{{ forecast(fs.days_to_full) }}
            <small v-if="fs.growth_bytes_per_day_7d != null">{{ growth(fs.growth_bytes_per_day_7d) }}</small>
          </td>
          <td class="storage-wide">
            <details>
              <summary>{{ t('storage.inodes') }} {{ percent(fs.inode_usage_percent) }} · {{ t('storage.volumes') }}</summary>
              <small>{{ t('storage.inodes') }} · {{ formatNumber(fs.current.inodes_used) }} / {{ formatNumber(fs.current.inodes_total) }}</small>
              <template v-if="fs.volumes_bytes != null && fs.unattributed_bytes != null && !fs.breakdown_unavailable_reason">
                <small>{{ t('storage.volumes') }} · {{ formatBytes(fs.volumes_bytes) }}
                  <span v-if="fs.current.used_bytes"> · {{ percent(fs.volumes_bytes / fs.current.used_bytes * 100) }}</span>
                </small>
                <small>{{ t('storage.other', { size: formatBytes(fs.unattributed_bytes) }) }}</small>
              </template>
              <small v-else>{{ enumLabel('storage.reason', fs.breakdown_unavailable_reason || 'unknown_size') }}</small>
            </details>
          </td>
        </tr>
      </AppTable>
    </AppPanel>
    <AppPanel tag="section" class="detail-section volume-section">
      <template #header>
        <div class="volume-header">
          <h3>{{ t('storage.volumes') }}</h3>
          <AppSelect v-if="detail.volumes_state && filesystemOptions.length > 1"
            v-model="mount" :label="t('storage.filesystem')" :options="filesystemOptions" />
        </div>
        <p v-if="!sharedSnapshot">{{ snapshot(detail.volumes_state) }}</p>
      </template>
      <VolumeTable v-if="detail.volumes_state" :volumes="volumes" />
    </AppPanel>
  </div>
</template>

<style scoped>
.storage-detail { display: grid; grid-template-columns: minmax(0, 1fr); gap: 20px; }
.shared-snapshot { margin: 0 0 -8px; }
.volume-section { overflow: visible; }
.volume-header { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 8px; }
.volume-header h3 { margin: 0; }
.volume-header .app-select { max-width: min(100%, 20rem); }
.volume-header :deep(.app-select-menu) { left: auto; right: 0; }
summary { color: var(--interactive-primary); cursor: pointer; padding: 5px 0; }
small, p { display: block; color: var(--muted); }
p { font-size: .82rem; margin: 0 0 10px; }
</style>
