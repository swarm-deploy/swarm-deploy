<script setup lang="ts">
import { enumLabel, formatNumber, plural, t } from "../../i18n";
import { computed, onMounted, ref, watch } from "vue";

import { fetchClusterInfo } from "../../api/cluster";
import type { EnvironmentVariable, SwarmTaskDetails, SwarmTaskResources } from "../../api/types";
import { formatBytes, formatDate, formatNanoCPU } from "../../utils/format";
import { decodeBase64Utf8 } from "../../utils/realtime";
import AppCopyButton from "../common/AppCopyButton.vue";
import AppIdentifierList from "../common/AppIdentifierList.vue";
import TaskStatusBadge from "./TaskStatusBadge.vue";
import { AppTabList, AppTableEmpty } from "@swarm-deploy/uikit";
import TaskEventsPanel from "./TaskEventsPanel.vue";
import TaskLogsPanel from "./TaskLogsPanel.vue";
import TaskResourceTimeline from "./TaskResourceTimeline.vue";

const props = defineProps<{
  logsTaskId?: string;
  task: SwarmTaskDetails | null;
  loading: boolean;
  error: string;
}>();

const logsPanel = ref<InstanceType<typeof TaskLogsPanel> | null>(null);
const environmentSearch = ref("");
const revealed = ref(new Set<number>());
const showingTemplate = ref(new Set<number>());
const activeTab = ref("overview");
const usageEnabled = ref(false);

const tabs = computed(() => [
  { value: "overview", label: t("common.overview"), id: "task-overview-tab", panelId: "task-overview-panel" },
  ...(usageEnabled.value ? [{
    value: "usage", label: t("resourceProfiles.usageTab"), id: "task-usage-tab", panelId: "task-usage-panel",
  }] : []),
  { value: "environment", label: t("realtime.environment"), id: "task-environment-tab", panelId: "task-environment-panel" },
  { value: "events", label: t("realtime.events"), id: "task-events-tab", panelId: "task-events-panel" },
  ...(props.logsTaskId ? [{
    value: "logs", label: t("realtime.logs"), id: "task-logs-tab", panelId: "task-logs-panel",
  }] : []),
]);

interface ImageReferenceParts {
  name: string;
  tag: string;
  digest: string;
}

const imageReference = computed(() => parseImageReference(props.task?.image ?? ""));
const identifiers = computed(() => [
  { key: "task-id", label: t("realtime.taskId"), value: props.task?.id ?? "" },
  { key: "service-id", label: t("realtime.serviceId"), value: props.task?.service_id ?? "" },
  { key: "node-id", label: t("realtime.nodeId"), value: props.task?.node_id ?? "" },
  { key: "container-id", label: t("realtime.containerId"), value: props.task?.container_id ?? "" },
]);

type EnvironmentRow = EnvironmentVariable & { index: number };

const environmentRows = computed(() =>
  (props.task?.environment ?? []).map((variable, index) => ({ ...variable, index })),
);

const filteredEnvironment = computed(() => {
  const query = environmentSearch.value.trim().toLocaleLowerCase();
  const environment = environmentRows.value;
  if (!query) return environment;
  return environment.filter((variable) => variable.name.toLocaleLowerCase().includes(query));
});

onMounted(async () => {
  try {
    const info = await fetchClusterInfo();
    usageEnabled.value = info.journal_enabled === true;
  } catch {
    usageEnabled.value = false;
  }
});

watch(
  () => props.logsTaskId ?? props.task?.id,
  () => {
    activeTab.value = "overview";
    environmentSearch.value = "";
    revealed.value.clear();
    showingTemplate.value.clear();
  },
);

function parseImageReference(reference: string): ImageReferenceParts {
  const value = reference.trim();
  if (!value) return { name: "", tag: "", digest: "" };

  const digestSeparator = value.indexOf("@");
  const nameAndTag = digestSeparator === -1 ? value : value.slice(0, digestSeparator);
  const digest = digestSeparator === -1 ? "" : value.slice(digestSeparator + 1);
  const lastSlash = nameAndTag.lastIndexOf("/");
  const lastColon = nameAndTag.lastIndexOf(":");
  const hasTag = lastColon > lastSlash;

  return {
    name: hasTag ? nameAndTag.slice(0, lastColon) : nameAndTag,
    tag: hasTag ? nameAndTag.slice(lastColon + 1) : "",
    digest,
  };
}

function shortenedDigest(digest: string): string {
  const separator = digest.indexOf(":");
  if (separator === -1) return digest.length > 18 ? `${digest.slice(0, 8)}...${digest.slice(-7)}` : digest;

  const algorithm = digest.slice(0, separator);
  const value = digest.slice(separator + 1);
  return value.length > 18 ? `${algorithm}:${value.slice(0, 8)}...${value.slice(-7)}` : digest;
}

function displayedExitCode(task: SwarmTaskDetails): string {
  const state = task.current_state.trim().toLowerCase();
  const finished = ["complete", "completed", "failed", "rejected", "shutdown"].includes(state);
  return finished && task.exit_code !== undefined && task.exit_code !== null ? formatNumber(task.exit_code) : "—";
}

function toggleVariable(rows: Set<number>, index: number): void {
  if (!rows.delete(index)) rows.add(index);
}

function templateAction(variable: EnvironmentRow): string {
  return t(showingTemplate.value.has(variable.index) ? "realtime.showResolvedFor" : "realtime.showTemplateFor", { name: variable.name });
}

function decodedValue(variable: EnvironmentRow): string | null {
  const value = showingTemplate.value.has(variable.index) ? variable.value : variable.resolved_value ?? variable.value;
  return variable.encoded ? decodeBase64Utf8(value) : value;
}

function displayedValue(variable: EnvironmentRow): string {
  if (variable.encoded && !revealed.value.has(variable.index)) return "••••••••••••";
  const decoded = decodedValue(variable);
  if (decoded === null) return t("realtime.decodeFailure");
  return decoded === "" ? t("realtime.emptyValue") : decoded;
}

function hasResources(resources: SwarmTaskResources | undefined): boolean {
  return Boolean(resources && (resources.nano_cpus > 0 || resources.memory_bytes > 0));
}

function focusLogSearch(event: KeyboardEvent): void {
  logsPanel.value?.focusSearch(event);
}

function dismissLogSelect(event: KeyboardEvent): void {
  logsPanel.value?.dismissLogSelect(event);
}

defineExpose({ focusLogSearch, dismissLogSelect });
</script>

<template>
  <div class="realtime-task-details" :class="{ 'realtime-task-details--with-logs': logsTaskId }">
    <AppTabList v-model="activeTab" class="realtime-task-tabs" :tabs="tabs" :label="t('realtime.taskSections')" density="compact">
      <template #tab="{ tab }">
        <span>{{ tab.label }}</span>
        <span v-if="tab.value === 'environment' && !logsTaskId" class="realtime-task-tab-count" :aria-label="plural('realtime.variableCount', task?.environment.length ?? 0)">
          {{ formatNumber(task?.environment.length ?? 0) }}
        </span>
      </template>
    </AppTabList>

    <TaskLogsPanel v-if="activeTab === 'logs' && logsTaskId" :key="logsTaskId" ref="logsPanel" :task-id="logsTaskId" />
    <div v-else class="realtime-task-content" :key="activeTab">
      <AppTableEmpty v-if="loading && !task" :message="t('realtime.loadingTaskDetails')" />
      <AppTableEmpty v-else-if="error && !task" role="alert">{{ t('realtime.loadTaskError', { error }) }}</AppTableEmpty>

      <template v-if="task">
        <p v-if="error" class="realtime-inline-error" role="alert">{{ t('realtime.refreshError', { error }) }}</p>

        <div
          v-if="activeTab === 'overview'"
          id="task-overview-panel"
          class="realtime-task-tab-panel"
          role="tabpanel"
          aria-labelledby="task-overview-tab"
        >
        <section class="app-drawer-detail-section" aria-labelledby="task-runtime-title">
          <h4 id="task-runtime-title">{{ t('common.runtime') }}</h4>
          <dl class="realtime-task-runtime">
            <div>
              <dt>{{ t('common.state') }}</dt>
              <dd><TaskStatusBadge :state="task.current_state" /></dd>
            </div>
            <div><dt>{{ t('realtime.desired') }}</dt><dd>{{ enumLabel('taskStates', task.desired_state || '') || "—" }}</dd></div>
            <div><dt>{{ t('realtime.exitCode') }}</dt><dd>{{ displayedExitCode(task) }}</dd></div>
          </dl>
          <dl v-if="task.error" class="realtime-task-runtime-error">
            <div>
              <dt>{{ t('realtime.runtimeError') }}</dt>
              <dd :class="{ 'realtime-task-runtime-error--copyable': logsTaskId }">
                <span>{{ task.error }}</span>
                <AppCopyButton
                  v-if="logsTaskId"
                  :value="task.error"
                  color="var(--muted)"
                  :label="t('realtime.copyTaskError')"
                  :title="t('realtime.copyFullError')"
                  :copied-label="t('realtime.taskErrorCopied')"
                />
              </dd>
            </div>
          </dl>
        </section>

        <section class="app-drawer-detail-section" aria-labelledby="task-image-title">
          <h4 id="task-image-title">{{ t('common.image') }}</h4>
          <div v-if="task.image" class="realtime-task-image">
            <div class="realtime-task-image-primary">
              <code :title="imageReference.name">{{ imageReference.name }}</code>
              <AppCopyButton
                :key="task.id"
                :value="task.image"
                color="var(--muted)"
                :label="t('realtime.copyFullImage')"
                :copied-label="t('common.imageReferenceCopied')"
              />
            </div>
            <div v-if="imageReference.tag || imageReference.digest" class="realtime-task-image-meta">
              <span v-if="imageReference.tag" class="realtime-task-image-tag" :title="imageReference.tag">{{ imageReference.tag }}</span>
              <code v-if="imageReference.digest" class="realtime-task-image-digest" :title="imageReference.digest">{{ shortenedDigest(imageReference.digest) }}</code>
            </div>
          </div>
          <span v-else class="realtime-task-missing">—</span>
        </section>

        <section class="app-drawer-detail-section" aria-labelledby="task-identifiers-title">
          <h4 id="task-identifiers-title">{{ t('common.identifiers') }}</h4>
          <AppIdentifierList :key="task.id" class="realtime-task-identifiers" :identifiers="identifiers" />
        </section>

        <section class="app-drawer-detail-section" aria-labelledby="task-timestamps-title">
          <h4 id="task-timestamps-title">{{ t('common.timestamps') }}</h4>
          <dl class="realtime-task-timestamps">
            <div><dt>{{ t('common.created') }}</dt><dd><time :datetime="task.created_at">{{ formatDate(task.created_at) }}</time></dd></div>
            <div><dt>{{ t('common.updated') }}</dt><dd><time :datetime="task.updated_at">{{ formatDate(task.updated_at) }}</time></dd></div>
          </dl>
        </section>

        <section v-if="hasResources(task.reservations) || hasResources(task.limits)" class="app-drawer-detail-section" aria-labelledby="task-resources-title">
          <h4 id="task-resources-title">{{ t('common.resources') }}</h4>
          <dl class="realtime-task-resources">
            <div v-if="hasResources(task.reservations)">
              <dt>{{ t('realtime.reservations') }}</dt>
              <dd><span v-if="task.reservations?.nano_cpus">{{ formatNanoCPU(task.reservations.nano_cpus) }}</span><span v-if="task.reservations?.memory_bytes">{{ formatBytes(task.reservations.memory_bytes) }}</span></dd>
            </div>
            <div v-if="hasResources(task.limits)">
              <dt>{{ t('realtime.limits') }}</dt>
              <dd><span v-if="task.limits?.nano_cpus">{{ formatNanoCPU(task.limits.nano_cpus) }}</span><span v-if="task.limits?.memory_bytes">{{ formatBytes(task.limits.memory_bytes) }}</span></dd>
            </div>
          </dl>
        </section>
        </div>

        <div
          v-else-if="activeTab === 'usage'"
          id="task-usage-panel"
          class="realtime-task-tab-panel"
          role="tabpanel"
          aria-labelledby="task-usage-tab"
        >
          <TaskResourceTimeline :task-id="task.id" :enabled="usageEnabled" />
        </div>

        <section
          v-else-if="activeTab === 'environment'"
          id="task-environment-panel"
          class="app-drawer-detail-section"
          role="tabpanel"
          aria-labelledby="task-environment-tab"
        >
          <div class="realtime-task-section-title realtime-environment-title">
            <label class="realtime-env-search">
              <span class="sr-only">{{ t('realtime.searchEnvironment') }}</span>
              <svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5" /><path d="m16 16 4 4" /></svg>
              <input v-model="environmentSearch" type="search" :placeholder="t('realtime.searchVariables')" />
            </label>
          </div>

          <AppTableEmpty v-if="task.environment.length === 0" :message="t('realtime.noEnvironment')" />
          <AppTableEmpty v-else-if="filteredEnvironment.length === 0" :message="t('realtime.noMatchingVariables')" />
          <ul v-else class="realtime-environment-list">
            <li v-for="variable in filteredEnvironment" :key="variable.index" class="realtime-environment-row">
              <div class="realtime-environment-content">
                <code class="realtime-environment-name">{{ variable.name }}</code>
                <span class="realtime-environment-value" :class="{ 'realtime-environment-value--masked': variable.encoded && !revealed.has(variable.index), 'realtime-environment-value--error': variable.encoded && revealed.has(variable.index) && decodedValue(variable) === null }">{{ displayedValue(variable) }}</span>
              </div>
              <div class="realtime-environment-actions">
                <button
                  v-if="variable.resolved_value !== undefined"
                  type="button"
                  class="realtime-environment-action template-toggle"
                  :aria-label="templateAction(variable)"
                  :title="templateAction(variable)"
                  :aria-pressed="showingTemplate.has(variable.index)"
                  @click="toggleVariable(showingTemplate, variable.index)"
                ><span v-pre>{{}}</span></button>
                <button
                  v-if="variable.encoded"
                  type="button"
                  class="realtime-environment-action"
                  :aria-label="t(revealed.has(variable.index) ? 'realtime.hideValueFor' : 'realtime.showValueFor', { name: variable.name })"
                  :title="revealed.has(variable.index) ? t('realtime.hideValue') : t('realtime.showValue')"
                  @click="toggleVariable(revealed, variable.index)"
                >
                  <svg v-if="revealed.has(variable.index)" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 3 21 21M10.6 10.7a2 2 0 0 0 2.7 2.7M9.9 4.2A10.4 10.4 0 0 1 12 4c5.2 0 8.5 4.2 9.5 5.8a4 4 0 0 1 .5 1.2M6.6 6.6A14 14 0 0 0 2.5 11.8C3.5 13.4 6.8 17.6 12 17.6a10 10 0 0 0 4.1-.9" /></svg>
                  <svg v-else viewBox="0 0 24 24" aria-hidden="true"><path d="M2.5 12S6 6.5 12 6.5 21.5 12 21.5 12 18 17.5 12 17.5 2.5 12 2.5 12Z" /><circle cx="12" cy="12" r="2.5" /></svg>
                </button>
                <AppCopyButton
                  :value="decodedValue(variable)"
                  color="var(--muted)"
                  :label="t('realtime.copyValueFor', { name: variable.name })"
                  :title="t('realtime.copyValue')"
                  :copied-label="t('realtime.valueCopiedFor', { name: variable.name })"
                />
              </div>
            </li>
          </ul>
        </section>

        <TaskEventsPanel v-else :task="task" />
      </template>
    </div>
  </div>
</template>

<style scoped>
.realtime-task-details { min-width: 0; }
.realtime-task-details--with-logs { display: flex; min-height: 0; flex: 1 1 auto; flex-direction: column; }
.realtime-task-tabs { position: sticky; z-index: 2; top: 0; padding: 0 6px; border-bottom: 1px solid var(--border-subtle); background: var(--surface-modal); }
.realtime-task-tabs :deep(.app-tabs-tab) { display: inline-flex; align-items: center; gap: 6px; font-size: .76rem; font-weight: 600; }
.realtime-task-tab-count { min-width: 20px; height: 18px; display: inline-grid; place-items: center; border-radius: 999px; background: var(--surface-muted-strong); color: var(--muted); padding: 0 5px; font-size: .65rem; font-variant-numeric: tabular-nums; }
.realtime-task-tabs :deep(.app-tabs-tab--active) .realtime-task-tab-count { color: inherit; }
.realtime-task-content { min-width: 0; }
.realtime-task-details--with-logs .realtime-task-tabs { position: static; flex: 0 0 auto; overflow-x: auto; }
.realtime-task-details--with-logs .realtime-task-tabs :deep(.app-tabs-tab) { flex-shrink: 0; }
.realtime-task-details--with-logs .realtime-task-tabs :deep(.app-tabs-tab:focus-visible) { outline-offset: -2px; }
.realtime-task-details--with-logs .realtime-task-content { min-height: 0; flex: 1 1 auto; overflow: auto; overscroll-behavior: contain; }
.realtime-task-tab-panel { min-width: 0; }
.realtime-task-section-title { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.realtime-task-runtime, .realtime-task-timestamps { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; margin: 0; }
.realtime-task-runtime > div, .realtime-task-timestamps > div, .realtime-task-resources > div { min-width: 0; display: grid; align-content: start; gap: 4px; }
.realtime-task-runtime dt, .realtime-task-timestamps dt, .realtime-task-resources dt, .realtime-task-runtime-error dt { color: var(--muted); font-size: .68rem; }
.realtime-task-runtime dd, .realtime-task-timestamps dd, .realtime-task-resources dd, .realtime-task-runtime-error dd { min-width: 0; margin: 0; font-size: .78rem; overflow-wrap: anywhere; }
.realtime-task-runtime-error { margin: 0; border-top: 1px solid var(--border-subtle); padding-top: 10px; }
.realtime-task-runtime-error > div { display: grid; gap: 4px; }
.realtime-task-runtime-error dd { color: var(--error); line-height: 1.4; }
.realtime-task-runtime-error--copyable { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: start; gap: 8px; }
.realtime-task-image { min-width: 0; display: grid; gap: 8px; }
.realtime-task-image-primary { min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr) 28px; align-items: center; gap: 8px; }
.realtime-task-image-primary code { min-width: 0; overflow: hidden; color: var(--text); font-size: .75rem; font-weight: 400; text-overflow: ellipsis; white-space: nowrap; }
.realtime-task-image-meta { min-width: 0; display: flex; align-items: center; gap: 10px; }
.realtime-task-image-tag { flex: 0 1 auto; max-width: 42%; overflow: hidden; border: 0; border-radius: 999px; background: var(--surface-muted-strong); color: var(--text); padding: 3px 9px; font: 400 .68rem/1.2 ui-monospace, SFMono-Regular, Menlo, monospace; text-overflow: ellipsis; white-space: nowrap; }
.realtime-task-image-digest { min-width: 0; overflow: hidden; color: var(--muted); font-size: .68rem; text-overflow: ellipsis; white-space: nowrap; }
.realtime-task-missing { color: var(--muted); font-size: .78rem; }
.realtime-task-timestamps { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
.realtime-task-timestamps time { color: var(--text); font-variant-numeric: tabular-nums; }
.realtime-task-resources { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; margin: 0; }
.realtime-task-resources dd { display: flex; flex-wrap: wrap; gap: 6px 12px; font-variant-numeric: tabular-nums; }
.realtime-environment-title { justify-content: flex-end; margin: -14px -14px 0; border-bottom: 1px solid var(--border-subtle); background: var(--surface-card-muted); padding: 12px 14px; }
.realtime-env-search { position: relative; width: 100%; }
.realtime-env-search svg { position: absolute; top: 50%; left: 9px; width: 14px; height: 14px; color: var(--muted); fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linecap: round; transform: translateY(-50%); pointer-events: none; }
.realtime-env-search input { width: 100%; height: 32px; border: 1px solid var(--border-default); border-radius: 6px; background: var(--surface-input); color: var(--text); padding: 5px 9px 5px 29px; font: inherit; font-size: .72rem; }
.realtime-env-search input::placeholder { color: var(--muted); }
.realtime-env-search input:focus-visible, .realtime-task-details button:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 2px; }
.realtime-environment-list { margin: 0; padding: 0; list-style: none; }
.realtime-environment-row { min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: 12px; padding: 10px 2px; border-bottom: 1px solid var(--border-subtle); }
.realtime-environment-row:first-child { padding-top: 4px; }
.realtime-environment-row:last-child { padding-bottom: 4px; border-bottom: 0; }
.realtime-environment-content { min-width: 0; display: grid; gap: 3px; }
.realtime-environment-name { min-width: 0; color: var(--text); font: 600 .73rem/1.35 ui-monospace, SFMono-Regular, Menlo, monospace; overflow-wrap: anywhere; }
.realtime-environment-value { min-width: 0; color: var(--muted); font: .69rem/1.45 ui-monospace, SFMono-Regular, Menlo, monospace; white-space: pre-wrap; overflow-wrap: anywhere; word-break: break-word; }
.realtime-environment-value--masked { color: var(--muted); letter-spacing: .08em; user-select: none; }
.realtime-environment-value--error { color: var(--error); }
.realtime-environment-actions { display: flex; align-items: center; justify-content: flex-end; gap: 2px; }
.realtime-environment-action { display: inline-grid; place-items: center; width: 28px; height: 28px; border: 0; border-radius: 5px; background: transparent; color: var(--muted); padding: 0; transform: none; filter: none; }
.realtime-environment-action:hover { background: var(--surface-hover); color: var(--text); transform: none; filter: none; }
.template-toggle { font: 600 .68rem/1 ui-monospace, monospace; }
.template-toggle[aria-pressed="true"] { color: var(--accent); background: var(--surface-hover); }
.realtime-environment-action svg { width: 16px; height: 16px; fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linecap: round; stroke-linejoin: round; }
.realtime-inline-error { margin: 10px 14px 0; border: 1px solid var(--warning-border); border-radius: 7px; background: var(--warning-muted); color: var(--warning); padding: 8px 10px; font-size: .76rem; }


@media (max-width: 460px) {
  .realtime-task-timestamps, .realtime-task-resources { grid-template-columns: minmax(0, 1fr); }
  .realtime-environment-title { align-items: stretch; flex-direction: column; }
  .realtime-env-search { width: 100%; }
  .realtime-env-search input { font-size: 16px; }
}
</style>
