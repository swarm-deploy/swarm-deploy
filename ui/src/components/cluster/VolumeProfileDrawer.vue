<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { ApiError } from "../../api/client";
import { fetchVolumeProfile, type VolumeProfile, type VolumeSummary } from "../../api/storage";
import { enumLabel, formatNumber, t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppDrawer from "../common/AppDrawer.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";
import AppTable from "../common/AppTable.vue";
import AppTableEmpty from "../common/AppTableEmpty.vue";
import VolumeHistory from "./VolumeHistory.vue";
import { growth, size, snapshot } from "./storage";

const props = defineProps<{ volume: VolumeSummary }>();
defineEmits<{ close: [] }>();
const profile = ref<VolumeProfile>();
const errorKey = ref("");
const risks = computed(() => profile.value?.summary.references_available
  ? profile.value.summary.references.filter(item => ["multiple", "mismatch", "none"].includes(item.placement))
  : []);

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
      <div>
        <small>{{ t('storage.node') }} · {{ profile.summary.node_id }}</small>
        <div class="volume-head">
          <strong>{{ size(profile.summary) }}</strong>
          <AppStatusBadge :variant="profile.summary.status === 'IN_USE' ? 'success' : 'neutral'">
            {{ enumLabel('storage.status', profile.summary.status) }}
          </AppStatusBadge>
        </div>
        <p v-if="profile.summary.sizing_status !== 'OK'" class="warning">
          {{ enumLabel('storage.sizing', profile.summary.sizing_status) }}
          <template v-if="profile.summary.sized_at"> · {{ t('storage.measurement') }} {{ formatDate(profile.summary.sized_at) }}</template>
        </p>
        <p v-if="profile.summary.volumes_state?.stale" class="warning">{{ snapshot(profile.summary.volumes_state) }}</p>
        <small v-if="profile.parent_filesystem">{{ profile.parent_filesystem.current.device }} · {{ profile.parent_filesystem.current.mount_point }}</small>
        <small v-else>{{ t('storage.unbound') }}</small>
        <p v-if="profile.filesystems_state?.stale" class="warning">{{ snapshot(profile.filesystems_state) }}</p>
      </div>
      <section v-if="risks.length" class="placement-risk">
        <h3>{{ t('storage.placementRisk') }}</h3>
        <p v-for="item in risks" :key="item.service_name">
          <strong>{{ item.service_name }}</strong> · {{ enumLabel('storage.placement', item.placement) }}
        </p>
      </section>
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
      <h3>{{ t('storage.history') }}</h3>
      <VolumeHistory v-if="profile.timeline.length" :points="profile.timeline" />
      <AppTableEmpty v-else />
      <h3>{{ t('storage.references') }}</h3>
      <p v-if="!profile.summary.references_available">{{ t('storage.specUnavailable') }}</p>
      <p v-else-if="!profile.summary.references.length">{{ t('storage.noReferences') }}</p>
      <template v-else>
        <div v-for="item in profile.summary.references" :key="item.service_name">
          <strong>{{ item.service_name }}</strong>
          <p v-if="!risks.includes(item)">{{ enumLabel('storage.placement', item.placement) }}</p>
          <small v-if="item.matching_node_ids.length">{{ item.matching_node_ids.join(', ') }}</small>
        </div>
        <small>{{ t('storage.constraints') }}</small>
      </template>
      <details>
        <summary>{{ t('storage.details') }}</summary>
        <small>{{ t('storage.filesystems') }} · {{ snapshot(profile.filesystems_state) }}</small>
        <small>{{ t('storage.volumes') }} · {{ snapshot(profile.summary.volumes_state) }}</small>
        <small v-if="profile.summary.sized_at">{{ t('storage.measurement') }} · {{ formatDate(profile.summary.sized_at) }}</small>
        <small v-if="profile.summary.inode_count != null">{{ t('storage.inodes') }} · {{ formatNumber(profile.summary.inode_count) }}</small>
        <small v-if="profile.summary.growth_bytes_per_day_7d != null">{{ t('storage.growth') }} · {{ growth(profile.summary.growth_bytes_per_day_7d) }}</small>
      </details>
    </div>
  </AppDrawer>
</template>

<style scoped>
.profile { display: grid; gap: 12px; padding: 16px; }
.profile > * { min-width: 0; }
h2, .profile { overflow-wrap: anywhere; }
h3, p { margin: 0; }
h3 { margin-top: 4px; font-size: 1rem; }
.volume-head { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 12px; margin: 6px 0; }
.volume-head strong { font-size: 1.25rem; }
.volume-head .app-status-badge { white-space: normal; }
.placement-risk { background: var(--warning-muted); border-inline-start: 3px solid var(--warning); padding: 10px 12px; }
.placement-risk h3 { margin: 0; font-size: .9rem; }
.placement-risk p, details small { margin-top: 6px; }
.warning { color: var(--warning); font-size: .84rem; }
summary { color: var(--interactive-primary); cursor: pointer; padding: 6px 0; }
small { display: block; color: var(--muted); }
</style>
