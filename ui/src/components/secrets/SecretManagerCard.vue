<script setup lang="ts">
import { formatNumber, plural, t } from "../../i18n";
import { computed, ref } from "vue";

import type { SecretManagerInfo } from "../../api/types";
import { safeExternalLink } from "../../utils/externalLink";
import AppButton from "../common/AppButton.vue";
import AppDrawer from "../common/AppDrawer.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";

type ManagerStatus = "healthy" | "syncing" | "error" | "unavailable";

const props = withDefaults(defineProps<{
  manager: SecretManagerInfo;
  managedCount: number;
  syncing?: boolean;
  syncError?: string;
  feedback?: string;
}>(), {
  syncing: false,
  syncError: "",
  feedback: "",
});

const emit = defineEmits<{
  sync: [];
}>();

const drawerOpen = ref(false);

const title = computed(() => props.manager.provider?.name?.trim() || t("secrets.cloudSecretsManager"));

const docLink = computed(() => safeExternalLink(props.manager.provider?.links?.doc));
const managerLink = computed(() => safeExternalLink(props.manager.provider?.links?.manager));

const status = computed<ManagerStatus>(() => {
  if (props.syncing) {
    return "syncing";
  }
  if (props.syncError) {
    return "error";
  }
  if (!props.manager.available) {
    return "unavailable";
  }
  if (props.manager.error) {
    return "error";
  }

  return "healthy";
});

const statusLabel = computed(() => ({
  healthy: t("secrets.healthy"),
  syncing: t("secrets.syncing"),
  error: t("common.error"),
  unavailable: t("common.unavailable"),
})[status.value]);

const statusVariant = computed(() => ({
  healthy: "success",
  syncing: "info",
  error: "error",
  unavailable: "neutral",
} as const)[status.value]);

const statusMessage = computed(() => props.syncError || props.manager.error || "");

const relativeSyncTime = computed(() => {
  if (!props.manager.last_sync_at) {
    return "";
  }

  const timestamp = new Date(props.manager.last_sync_at).valueOf();
  if (Number.isNaN(timestamp)) {
    return "";
  }

  const elapsedMinutes = Math.max(0, Math.floor((Date.now() - timestamp) / 60000));
  if (elapsedMinutes < 1) {
    return t("secrets.justNow");
  }
  if (elapsedMinutes < 60) {
    return t("secrets.agoMinutes", { count: formatNumber(elapsedMinutes) });
  }

  const elapsedHours = Math.floor(elapsedMinutes / 60);
  if (elapsedHours < 24) {
    return plural("secrets.agoHours", elapsedHours);
  }

  const elapsedDays = Math.floor(elapsedHours / 24);
  return plural("secrets.agoDays", elapsedDays);
});

const relativeNextSyncTime = computed(() => {
  if (!props.manager.next_sync_at) {
    return "";
  }

  const timestamp = new Date(props.manager.next_sync_at).valueOf();
  if (Number.isNaN(timestamp)) {
    return "";
  }

  const remainingMinutes = Math.ceil((timestamp - Date.now()) / 60000);
  if (remainingMinutes <= 0) {
    return t("secrets.dueNow");
  }
  if (remainingMinutes < 60) {
    return t("secrets.inMinutes", { count: formatNumber(remainingMinutes) });
  }

  const remainingHours = Math.ceil(remainingMinutes / 60);
  if (remainingHours < 24) {
    return plural("secrets.inHours", remainingHours);
  }

  const remainingDays = Math.ceil(remainingHours / 24);
  return plural("secrets.inDays", remainingDays);
});

const managedSecretsLabel = computed(() => (
  plural("common.secretCount", props.managedCount)
));

const summaryLabel = computed(() => statusMessage.value || [
  managedSecretsLabel.value,
  relativeSyncTime.value || t("secrets.neverSynced"),
].join(" · "));

const drawerTitleID = computed(() => (
  `secret-manager-${props.manager.stack}-${props.manager.service}-title`.replace(/[^a-zA-Z0-9_-]/g, "-")
));

const syncDisabled = computed(() => (
  props.syncing || !props.manager.controllable || !props.manager.available
));
</script>

<template>
  <div class="secret-manager-resource">
    <button
      type="button"
      class="secret-manager-row"
      :aria-label="t('secrets.openManagerDetails', { manager: title })"
      @click="drawerOpen = true"
    >
      <span class="secret-manager-icon" aria-hidden="true">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <path d="M7 18h10a4 4 0 0 0 .7-7.94A6 6 0 0 0 6.34 8.2 5 5 0 0 0 7 18Z" />
        </svg>
      </span>
      <span class="secret-manager-row-copy">
        <strong>{{ title }}</strong>
        <span :class="{ 'secret-manager-summary--error': statusMessage }">{{ summaryLabel }}</span>
      </span>
      <AppStatusBadge
        class="secret-manager-badge"
        :class="`secret-manager-badge--${status}`"
        :variant="statusVariant"
        filled
        role="status"
      >
        <span v-if="syncing" class="secret-manager-spinner" aria-hidden="true" />
        {{ statusLabel }}
      </AppStatusBadge>
      <svg class="secret-manager-chevron" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
        <path d="m9 6 6 6-6 6" />
      </svg>
    </button>

    <AppDrawer
      :open="drawerOpen"
      :labelledby="drawerTitleID"
      panel-class="secret-manager-drawer"
      @close="drawerOpen = false"
    >
      <template #title>
        <div class="secret-manager-drawer-heading">
          <span class="secret-manager-icon" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
              <path d="M7 18h10a4 4 0 0 0 .7-7.94A6 6 0 0 0 6.34 8.2 5 5 0 0 0 7 18Z" />
            </svg>
          </span>
          <h2 :id="drawerTitleID">{{ title }}</h2>
        </div>
      </template>
      <template #actions>
        <AppStatusBadge
          class="secret-manager-badge"
          :class="`secret-manager-badge--${status}`"
          :variant="statusVariant"
          filled
          role="status"
        >
          <span v-if="syncing" class="secret-manager-spinner" aria-hidden="true" />
          {{ statusLabel }}
        </AppStatusBadge>
      </template>

      <div class="secret-manager-drawer-content">
        <p class="secret-manager-description">{{ t('secrets.providesExternalSecrets') }}</p>
        <dl class="secret-manager-details">
          <div>
            <dt>{{ t('common.secrets') }}</dt>
            <dd>{{ formatNumber(managedCount) }}</dd>
          </div>
          <div>
            <dt>{{ t('secrets.lastSync') }}</dt>
            <dd>{{ relativeSyncTime || t('secrets.neverSynced') }}</dd>
          </div>
          <div>
            <dt>{{ t('secrets.nextSync') }}</dt>
            <dd>{{ relativeNextSyncTime || t('common.notApplicable') }}</dd>
          </div>
        </dl>
        <p v-if="statusMessage" class="secret-manager-message secret-manager-message--error" role="alert">{{ statusMessage }}</p>
        <p v-else-if="feedback" class="secret-manager-message" role="status">{{ feedback }}</p>
      </div>

      <template #footer>
        <div class="secret-manager-drawer-actions">
          <AppButton
            class="secret-manager-sync"
            :disabled="syncDisabled"
            :aria-label="syncing ? t('secrets.synchronizingSecrets') : t('secrets.synchronizeSecrets')"
            @click="emit('sync')"
          >
            <span v-if="syncing" class="secret-manager-spinner" aria-hidden="true" />
            {{ syncing ? t('secrets.syncing') : t('secrets.sync') }}
          </AppButton>
          <a
            v-if="managerLink"
            class="secret-manager-manage"
            :href="managerLink"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ t('secrets.openManager', { manager: title }) }}
          </a>
          <a
            v-if="docLink"
            class="secret-manager-docs"
            :href="docLink"
            target="_blank"
            rel="noopener noreferrer"
          >
            {{ t('secrets.documentation') }}
          </a>
        </div>
      </template>
    </AppDrawer>
  </div>
</template>

<style scoped>
.secret-manager-resource {
  min-width: 0;
}

.secret-manager-row {
  width: 100%;
  min-height: 64px;
  display: grid;
  grid-template-columns: 34px minmax(0, 1fr) auto 20px;
  align-items: center;
  gap: 10px;
  border: 1px solid var(--border-default);
  border-radius: 10px;
  background: var(--surface-card-soft);
  color: var(--text);
  padding: 10px 12px;
  text-align: left;
  transform: none;
  filter: none;
}

.secret-manager-row:hover {
  border-color: var(--accent-border);
  background: var(--surface-hover);
  transform: none;
  filter: none;
}

.secret-manager-row:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 2px;
}

.secret-manager-icon {
  width: 34px;
  height: 34px;
  display: inline-grid;
  flex: 0 0 auto;
  place-items: center;
  border-radius: 8px;
  background: var(--surface-muted);
  color: var(--accent-strong);
}

.secret-manager-icon svg {
  width: 21px;
  height: 21px;
}

.secret-manager-row-copy {
  min-width: 0;
  display: grid;
  gap: 2px;
}

.secret-manager-row-copy strong,
.secret-manager-row-copy > span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.secret-manager-row-copy strong {
  font-size: .92rem;
  font-weight: 650;
}

.secret-manager-row-copy > span {
  color: var(--muted);
  font-size: .76rem;
}

.secret-manager-row-copy .secret-manager-summary--error {
  color: var(--error);
}

.secret-manager-badge {
  min-height: 23px;
  padding: 3px 8px;
  font-size: .72rem;
  font-weight: 650;
}

.secret-manager-badge--syncing {
  color: var(--accent-strong);
  background: var(--accent-muted);
}

.app-status-badge.secret-manager-badge--unavailable {
  border-color: var(--border-default);
}

.secret-manager-chevron {
  width: 18px;
  height: 18px;
  color: var(--muted);
}

.secret-manager-drawer-heading {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 10px;
}

.secret-manager-drawer-heading h2 {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.secret-manager-drawer-content {
  display: grid;
  gap: 16px;
  padding: 18px;
}

.secret-manager-description {
  margin: 0;
  color: var(--muted);
  font-size: .84rem;
  line-height: 1.45;
}

.secret-manager-details {
  margin: 0;
}

.secret-manager-details > div {
  min-height: 48px;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 16px;
  border-bottom: 1px solid var(--line);
}

.secret-manager-details > div:first-child {
  border-top: 1px solid var(--line);
}

.secret-manager-details dt {
  color: var(--muted);
  font-size: .8rem;
}

.secret-manager-details dd {
  margin: 0;
  color: var(--text);
  font-size: .82rem;
  font-weight: 600;
  text-align: right;
}

.secret-manager-message {
  margin: 0;
  color: var(--muted);
  font-size: .78rem;
  line-height: 1.4;
  overflow-wrap: anywhere;
}

.secret-manager-message--error {
  color: var(--error);
}

.secret-manager-drawer-actions {
  display: grid;
  gap: 10px;
}

.secret-manager-sync {
  width: 100%;
}

.secret-manager-manage,
.secret-manager-docs {
  justify-self: center;
  color: var(--accent-strong);
  font-size: .82rem;
  font-weight: 600;
  text-align: center;
  text-decoration: none;
}

.secret-manager-manage:hover,
.secret-manager-docs:hover {
  text-decoration: underline;
  text-underline-offset: 3px;
}

.secret-manager-spinner {
  width: 12px;
  height: 12px;
  flex: 0 0 auto;
  border: 2px solid currentColor;
  border-right-color: transparent;
  border-radius: 50%;
  animation: secret-manager-spin .75s linear infinite;
}

@media (min-width: 651px) {
  .secret-manager-row {
    max-width: 680px;
  }
}

@media (max-width: 650px) {
  .secret-manager-row {
    grid-template-columns: 34px minmax(0, 1fr) auto 16px;
    gap: 8px;
    padding: 9px 10px;
  }

  .secret-manager-row-copy strong {
    font-size: .88rem;
  }

  .secret-manager-badge {
    padding-inline: 7px;
  }

  .secret-manager-drawer-content {
    gap: 14px;
    padding: 14px 12px;
  }
}

@keyframes secret-manager-spin {
  to { transform: rotate(360deg); }
}
</style>
