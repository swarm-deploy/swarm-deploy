<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { fetchStorageNode, type NodeStorage } from "../../api/storage";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatBytes } from "../../utils/format";
import AppButton from "../common/AppButton.vue";
import AppPanel from "../common/AppPanel.vue";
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
const attached = computed(() => detail.value?.volumes.filter(volume => volume.fs_mount_point &&
  (!mount.value || volume.fs_mount_point === mount.value)) ?? []);
const unbound = computed(() => detail.value?.volumes.filter(volume => !volume.fs_mount_point) ?? []);

onMounted(async () => {
  try {
    detail.value = await fetchStorageNode(props.nodeId);
  } catch {
    failed.value = true;
  }
});
</script>

<template>
  <AppTableEmpty v-if="failed" role="alert" :message="t('storage.unavailable')" />
  <AppTableEmpty v-else-if="!detail" role="status" :message="t('common.loading')" />
  <AppTableEmpty v-else-if="!detail.filesystems_state && !detail.volumes_state" />
  <div v-else class="storage-detail">
    <AppPanel tag="section" class="detail-section">
      <template #header>
        <h3>{{ t('storage.filesystems') }}</h3>
        <p>{{ snapshot(detail.filesystems_state) }}</p>
      </template>
      <AppTableEmpty v-if="!detail.filesystems.length" :message="detail.filesystems_state ? t('storage.noFilesystems') : t('common.noData')" />
      <AppTable v-else wrap-class="storage-table" :aria-label="t('storage.filesystems')">
        <template #head>
          <tr>
            <th>{{ t('storage.filesystem') }}</th>
            <th>{{ t('storage.used') }}</th>
            <th>{{ t('storage.available') }}</th>
            <th>{{ t('storage.inodes') }}</th>
            <th>{{ t('storage.mode') }}</th>
            <th>{{ t('storage.forecast') }}</th>
            <th>{{ t('storage.volumes') }}</th>
          </tr>
        </template>
        <tr v-for="fs in detail.filesystems" :key="fs.current.device">
          <td>
            <button type="button" class="storage-link storage-device" :aria-pressed="mount === fs.current.mount_point"
              @click="mount = mount === fs.current.mount_point ? '' : fs.current.mount_point">
              <span>{{ fs.current.mount_point }}</span>
              <small>{{ fs.current.device }} · {{ fs.current.fs_type }}</small>
            </button>
          </td>
          <td :data-label="t('storage.used')">{{ formatBytes(fs.current.used_bytes) }} / {{ formatBytes(fs.current.total_bytes) }}<small>{{ percent(fs.usage_percent) }}</small></td>
          <td :data-label="t('storage.available')">{{ formatBytes(fs.current.available_bytes) }}</td>
          <td :data-label="t('storage.inodes')">{{ formatNumber(fs.current.inodes_used) }} / {{ formatNumber(fs.current.inodes_total) }}<small>{{ percent(fs.inode_usage_percent) }}</small></td>
          <td class="storage-end"><AppStatusBadge :variant="fs.current.read_only ? 'warning' : 'neutral'">{{ t(fs.current.read_only ? 'storage.ro' : 'storage.rw') }}</AppStatusBadge></td>
          <td :data-label="t('storage.forecast')">{{ forecast(fs.days_to_full) }}
            <small v-if="fs.growth_bytes_per_day_7d != null">{{ growth(fs.growth_bytes_per_day_7d) }}</small>
          </td>
          <td class="storage-wide" :data-label="t('storage.volumes')">
            <template v-if="fs.volumes_bytes != null && fs.unattributed_bytes != null && !fs.breakdown_unavailable_reason">
              {{ formatBytes(fs.volumes_bytes) }}
              <span v-if="fs.current.used_bytes"> · {{ percent(fs.volumes_bytes / fs.current.used_bytes * 100) }}</span>
              <small>{{ t('storage.other', { size: formatBytes(fs.unattributed_bytes) }) }}</small>
            </template>
            <span v-else>{{ enumLabel('storage.reason', fs.breakdown_unavailable_reason || 'unknown_size') }}</span>
          </td>
        </tr>
      </AppTable>
    </AppPanel>
    <AppPanel tag="section" class="detail-section">
      <template #header>
        <h3>{{ t('storage.volumes') }} {{ mount }}</h3>
        <p>{{ snapshot(detail.volumes_state) }}</p>
        <AppButton v-if="mount" compact variant="secondary" @click="mount = ''">{{ t('storage.allFilesystems') }}</AppButton>
      </template>
      <VolumeTable v-if="detail.volumes_state" :volumes="attached" />
    </AppPanel>
    <AppPanel v-if="unbound.length" tag="section" class="detail-section">
      <template #header><h3>{{ t('storage.unbound') }}</h3></template>
      <VolumeTable :volumes="unbound" />
    </AppPanel>
  </div>
</template>

<style scoped>
.storage-detail { display: grid; gap: 20px; min-width: 0; }
h3 { overflow-wrap: anywhere; }
small, p { display: block; color: var(--muted); }
p { font-size: .82rem; margin: 0 0 10px; }
</style>
