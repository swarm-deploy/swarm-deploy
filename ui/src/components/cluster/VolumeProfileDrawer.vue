<script setup lang="ts">
import { onMounted, ref } from "vue";
import { ApiError } from "../../api/client";
import { fetchVolumeProfile, type VolumeProfile, type VolumeSummary } from "../../api/storage";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppDrawer from "../common/AppDrawer.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import VolumeHistory from "./VolumeHistory.vue";
import { growth, size, snapshot } from "./storage";

const props = defineProps<{ volume: VolumeSummary }>();
defineEmits<{ close: [] }>();
const profile = ref<VolumeProfile>();
const errorKey = ref("");
onMounted(async () => {
  try {
    profile.value = await fetchVolumeProfile(props.volume.node_id, props.volume.volume_name);
  } catch (error) {
    errorKey.value = error instanceof ApiError && error.status === 404 ? "storage.gone" : "storage.unavailable";
  }
});
</script>

<template>
  <AppDrawer open labelledby="volume-title" @close="$emit('close')">
    <template #title><h2 id="volume-title">{{ volume.volume_name }}</h2></template>
    <AppTableEmpty v-if="errorKey" role="alert" :message="t(errorKey)" />
    <AppTableEmpty v-else-if="!profile" role="status" :message="t('common.loading')" />
    <div v-else class="profile">
      <AppTable summary :aria-label="t('storage.volume')">
        <tr><th>{{ t('storage.node') }}</th><td>{{ profile.summary.node_id }}</td></tr>
        <tr><th>{{ t('storage.filesystem') }}</th><td>
          <template v-if="profile.parent_filesystem">{{ profile.parent_filesystem.current.device }} · {{ profile.parent_filesystem.current.mount_point }}</template>
          <template v-else>{{ t('storage.unbound') }}</template>
          <small>{{ snapshot(profile.filesystems_state) }}</small>
        </td></tr>
        <tr><th>{{ t('common.status') }}</th><td>{{ enumLabel('storage.status', profile.summary.status) }} · {{ snapshot(profile.summary.volumes_state) }}</td></tr>
        <tr><th>{{ t('storage.size') }}</th><td>{{ size(profile.summary) }} · {{ enumLabel('storage.sizing', profile.summary.sizing_status) }}
          <small v-if="profile.summary.sized_at">{{ formatDate(profile.summary.sized_at) }}</small>
        </td></tr>
        <tr v-if="profile.summary.inode_count != null"><th>{{ t('storage.inodes') }}</th><td>{{ formatNumber(profile.summary.inode_count) }}</td></tr>
        <tr v-if="profile.summary.growth_bytes_per_day_7d != null"><th>{{ t('storage.growth') }}</th><td>{{ growth(profile.summary.growth_bytes_per_day_7d) }}</td></tr>
      </AppTable>
      <h3>{{ t('storage.history') }}</h3>
      <VolumeHistory v-if="profile.timeline.length" :points="profile.timeline" />
      <AppTableEmpty v-else />
      <h3>{{ t('storage.attachments') }}</h3>
      <AppTable v-if="profile.summary.attachments.length" wrap-class="storage-table storage-mounts" :aria-label="t('storage.attachments')">
        <template #head><tr><th>{{ t('common.service') }}</th><th>{{ t('storage.container') }}</th><th>{{ t('storage.path') }}</th></tr></template>
        <tr v-for="mount in profile.summary.attachments" :key="mount.container_id + ':' + mount.destination">
          <td class="storage-wide" :data-label="t('common.service')">{{ mount.service_name || t('common.notApplicable') }}</td>
          <td class="storage-wide" :data-label="t('storage.container')">{{ mount.container_name || mount.container_id }} · {{ t(mount.container_running ? 'storage.running' : 'storage.stopped') }}</td>
          <td class="storage-wide" :data-label="t('storage.path')"><code>{{ mount.destination }}</code> · {{ t(mount.rw ? 'storage.rw' : 'storage.ro') }}</td>
        </tr>
      </AppTable>
      <p v-else>{{ t('storage.noMounts') }}</p>
      <h3>{{ t('storage.references') }}</h3>
      <p v-if="!profile.summary.references_available">{{ t('storage.specUnavailable') }}</p>
      <p v-else-if="!profile.summary.references.length">{{ t('storage.noReferences') }}</p>
      <template v-else>
        <div v-for="item in profile.summary.references" :key="item.service_name">
          <strong>{{ item.service_name }}</strong>
          <p>{{ enumLabel('storage.placement', item.placement) }}</p>
          <small v-if="item.matching_node_ids.length">{{ item.matching_node_ids.join(', ') }}</small>
        </div>
        <small>{{ t('storage.constraints') }}</small>
      </template>
    </div>
  </AppDrawer>
</template>

<style scoped>
.profile { display: grid; gap: 12px; padding: 16px; }
.profile > * { min-width: 0; }
h2, .profile { overflow-wrap: anywhere; }
h3, p { margin: 0; }
h3 { margin-top: 4px; font-size: 1rem; }
th { overflow-wrap: anywhere; }
small { display: block; color: var(--muted); }
</style>
