<script setup lang="ts">
import { ref } from "vue";
import type { StorageNode, VolumeSummary } from "../../api/storage";
import { enumLabel, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import VolumeProfileModal from "./VolumeProfileModal.vue";
import { nodeLink, size, snapshot } from "./storage";

defineProps<{ volumes: VolumeSummary[]; nodes?: StorageNode[] }>();
const selected = ref<VolumeSummary>();
</script>

<template>
  <AppTableEmpty v-if="!volumes.length" :message="t('storage.noVolumes')" />
  <AppTable v-else min-width="760px" :aria-label="t('storage.volumes')">
    <template #head>
      <tr>
        <th>{{ t('storage.volume') }}</th>
        <th v-if="nodes">{{ t('storage.node') }}</th>
        <th>{{ t('common.status') }}</th>
        <th>{{ t('storage.size') }}</th>
        <th>{{ t('storage.measurement') }}</th>
        <th>{{ t('storage.attachments') }}</th>
      </tr>
    </template>
    <tr v-for="volume in volumes" :key="volume.node_id + '/' + volume.volume_name">
      <td>
        <button type="button" class="volume-link" @click="selected = volume">{{ volume.volume_name }}</button>
        <small>{{ volume.fs_mount_point || t('storage.unbound') }}</small>
      </td>
      <td v-if="nodes">
        <RouterLink class="service-inline-link" :to="nodeLink(volume.node_id)">{{ nodes.find(node => node.node_id === volume.node_id)?.hostname || volume.node_id }}</RouterLink>
      </td>
      <td>
        <AppStatusBadge :variant="volume.status === 'IN_USE' ? 'success' : 'neutral'">{{ enumLabel('storage.status', volume.status) }}</AppStatusBadge>
        <small>{{ snapshot(volume.volumes_state) }}</small>
      </td>
      <td>{{ size(volume) }}</td>
      <td>
        <AppStatusBadge :variant="volume.sizing_status === 'OK' ? 'success' : 'warning'">{{ enumLabel('storage.sizing', volume.sizing_status) }}</AppStatusBadge>
        <small v-if="volume.sized_at">{{ formatDate(volume.sized_at) }}</small>
      </td>
      <td>
        <div v-for="mount in volume.attachments" :key="mount.container_id + ':' + mount.destination">
          {{ mount.service_name || mount.container_name || mount.container_id }} · <code>{{ mount.destination }}</code>
        </div>
        <span v-if="!volume.attachments.length">{{ t('storage.status.UNUSED') }}</span>
      </td>
    </tr>
  </AppTable>
  <Teleport v-if="selected" to=".app-root">
    <VolumeProfileModal :volume="selected" @close="selected = undefined" />
  </Teleport>
</template>

<style scoped>
td:first-child { min-width: 130px; }
td { overflow-wrap: anywhere; min-width: 90px; }
small { display: block; color: var(--muted); margin-top: 4px; }
.volume-link { font: inherit; text-align: left; padding: 0; border: 0; background: none; color: var(--interactive-primary); cursor: pointer; overflow-wrap: anywhere; }
.volume-link:hover { text-decoration: underline; }
</style>
