<script setup lang="ts">
import { ref } from "vue";
import type { StorageNode, VolumeSummary } from "../../api/storage";
import { enumLabel, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import VolumeProfileDrawer from "./VolumeProfileDrawer.vue";
import { nodeLink, size, snapshot } from "./storage";

defineProps<{ volumes: VolumeSummary[]; nodes?: StorageNode[] }>();
const selected = ref<VolumeSummary>();
</script>

<template>
  <AppTableEmpty v-if="!volumes.length" :message="t('storage.noVolumes')" />
  <AppTable v-else wrap-class="storage-table storage-volumes" :aria-label="t('storage.volumes')">
    <template #head>
      <tr>
        <th>{{ t('storage.volume') }}</th>
        <th>{{ t('storage.size') }}</th>
        <th v-if="nodes">{{ t('storage.node') }}</th>
        <th>{{ t('common.status') }}</th>
        <th>{{ t('storage.attachments') }}</th>
      </tr>
    </template>
    <tr v-for="volume in volumes" :key="volume.node_id + '/' + volume.volume_name">
      <td class="storage-wide">
        <button type="button" class="storage-link" aria-haspopup="dialog" @click="selected = volume">{{ volume.volume_name }}</button>
        <small>{{ volume.fs_mount_point || t('storage.unbound') }}</small>
      </td>
      <td class="volume-size">{{ size(volume) }}</td>
      <td v-if="nodes" class="storage-wide volume-node" :data-label="t('storage.node')">
        <RouterLink class="service-inline-link" :to="nodeLink(volume.node_id)">{{ nodes.find(node => node.node_id === volume.node_id)?.hostname || volume.node_id }}</RouterLink>
      </td>
      <td class="storage-wide">
        <AppStatusBadge :variant="volume.status === 'IN_USE' ? 'success' : 'neutral'">{{ enumLabel('storage.status', volume.status) }}</AppStatusBadge>
        <small v-if="volume.volumes_state?.stale || (nodes && !volume.volumes_state)" class="warning">{{ snapshot(volume.volumes_state) }}</small>
        <small v-if="volume.sizing_status !== 'OK'" class="warning">
          {{ enumLabel('storage.sizing', volume.sizing_status) }}
          <template v-if="volume.sized_at"> · {{ t('storage.measurement') }} {{ formatDate(volume.sized_at) }}</template>
        </small>
      </td>
      <td class="storage-wide" :class="{ 'storage-empty-mounts': !volume.attachments.length }">
        <div v-for="mount in volume.attachments" :key="mount.container_id + ':' + mount.destination">
          {{ mount.service_name || mount.container_name || mount.container_id }} · <code>{{ mount.destination }}</code>
        </div>
        <span v-if="!volume.attachments.length">{{ t('common.notApplicable') }}</span>
      </td>
    </tr>
  </AppTable>
  <Teleport v-if="selected" to=".app-root">
    <VolumeProfileDrawer :volume="selected" @close="selected = undefined" />
  </Teleport>
</template>

<style scoped>
small { display: block; color: var(--muted); margin-top: 4px; }
.warning { color: var(--warning); }
</style>
