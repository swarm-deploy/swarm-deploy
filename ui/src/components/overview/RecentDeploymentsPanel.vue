<script setup lang="ts">
import { useRouter } from "vue-router";
import { deploymentStatus, deploymentPhase } from "../../utils/deployments";
import { t } from "../../i18n";
import type { RouteLocationRaw } from "vue-router";
import AppPanel from "../common/AppPanel.vue";

import { useOverviewStore } from "../../stores/overview";
import { formatDate, shortCommitHash } from "../../utils/format";
import DeploymentIcon from "./DeploymentIcon.vue";

interface RecentDeploymentItem {
  id: string;
  status: string;
  startedAt: string;
  commit?: string;
  phase?: string;
  summary: string;
}

defineProps<{
  id: string;
  title: string;
  link: RouteLocationRaw;
  deployments: RecentDeploymentItem[];
  loading?: boolean;
  error?: string;
}>();

const store = useOverviewStore();
const router = useRouter();

function deploymentStatusClass(status: string): string {
  switch (status) {
    case "succeeded": return "stack-deployment--success";
    case "failed": return "stack-deployment--failed";
    case "running": return "stack-deployment--running";
    default: return "stack-deployment--unknown";
  }
}

function deploymentIcon(status: string): "check" | "failed" | "running" | "warning" {
  switch (status) {
    case "succeeded": return "check";
    case "failed": return "failed";
    case "running": return "running";
    default: return "warning";
  }
}

function deploymentTitle(status: string): string {
  switch (status) {
    case "succeeded": return t("deployments.completed");
    case "failed": return t("deployments.failed");
    case "running": return t("deployments.started");
    case "interrupted": return t("deployments.interrupted");
    case "superseded": return t("deployments.superseded");
    default: return t("deployments.updated");
  }
}

function openDeploymentFromKeyboard(event: KeyboardEvent, id: string) {
  if (event.target !== event.currentTarget || (event.key !== "Enter" && event.key !== " ")) return;
  event.preventDefault();
  void router.push({ name: 'deployment-details', params: { id: id } });
}
</script>

<template>
  <AppPanel tag="section" class="detail-section" :aria-labelledby="id">
    <template #header>
      <h3 :id="id"><RouterLink class="stack-deployments-link" :to="link">{{ title }}</RouterLink></h3>
    </template>
    <p v-if="loading" class="stack-panel-state" role="status">{{ t('deployments.loading') }}</p>
    <p v-else-if="error" class="stack-panel-state" role="alert">{{ t('deployments.loadError', { error }) }}</p>
    <p v-else-if="!deployments.length" class="stack-panel-state">{{ t('deployments.noDeployments') }}</p>
    <ol v-else class="stack-deployment-list">
      <li
        v-for="deployment in deployments"
        :key="deployment.id"
        class="stack-deployment"
        :class="deploymentStatusClass(deployment.status)"
        tabindex="0"
        :aria-label="t('deployments.openRecentDetails', { status: deploymentStatus(deployment.status, true) })"
        @click="router.push({ name: 'deployment-details', params: { id: deployment.id } })"
        @keydown="openDeploymentFromKeyboard($event, deployment.id)"
      >
        <span class="stack-deployment-icon"><DeploymentIcon :name="deploymentIcon(deployment.status)" /></span>
        <div class="stack-deployment-copy">
          <div class="stack-deployment-heading">
            <strong>{{ deploymentTitle(deployment.status) }}</strong>
            <time :datetime="deployment.startedAt">{{ formatDate(deployment.startedAt) }}</time>
          </div>
          <p class="stack-deployment-meta">
            <span>{{ t('common.commit') }}
              <button
                v-if="deployment.commit"
                type="button"
                class="stack-commit-button"
                :aria-label="t('deployments.openCommit', { commit: deployment.commit })"
                @click.stop="store.openCommitDetailsModal(deployment.commit)"
                @keydown.stop
              >
                {{ shortCommitHash(deployment.commit) }}
              </button>
              <span v-else>{{ t('deployments.notAvailable') }}</span>
            </span>
            <span v-if="deployment.phase">{{ t('common.phase') }} <strong>{{ deploymentPhase(deployment.phase, true) }}</strong></span>
          </p>
          <p class="stack-deployment-summary">{{ deployment.summary }}</p>
        </div>
      </li>
    </ol>
  </AppPanel>
</template>

<style scoped>
.stack-deployments-link { color: inherit; text-decoration: none; }
.stack-deployments-link:hover { color: var(--accent-strong); }
.stack-deployments-link:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 2px; }
.stack-panel-state { margin: 0; padding: 10px 0; border-block: 1px solid var(--border-subtle); color: var(--muted); font-size: .84rem; font-variant-numeric: tabular-nums; }
.stack-deployment-list { list-style: none; margin: 0; padding: 0; border-top: 1px solid var(--border-subtle); }
.stack-deployment { display: grid; grid-template-columns: 22px minmax(0, 1fr); gap: 8px; padding: 10px 0; border-bottom: 1px solid var(--border-subtle); cursor: pointer; }
.stack-deployment:hover .stack-deployment-copy strong { color: var(--accent-strong); }
.stack-deployment:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: -2px; }
.stack-deployment-icon { width: 22px; height: 22px; display: grid; place-items: center; color: var(--muted); }
.stack-deployment-icon :deep(svg) { width: 16px; height: 16px; }
.stack-deployment--success .stack-deployment-icon { color: var(--success); }
.stack-deployment--failed .stack-deployment-icon { color: var(--error); }
.stack-deployment--running .stack-deployment-icon { color: var(--info); }
.stack-deployment-copy { min-width: 0; display: grid; gap: 4px; }
.stack-deployment-heading { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; }
.stack-deployment-heading strong { font-size: .86rem; transition: color 120ms ease; }
.stack-deployment-heading time { color: var(--muted); font-size: .75rem; white-space: nowrap; }
.stack-deployment-meta, .stack-deployment-summary { margin: 0; }
.stack-deployment-meta { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 16px; color: var(--muted); font-size: .76rem; }
.stack-deployment-meta > span { display: inline-flex; gap: 4px; }
.stack-deployment-meta strong { color: var(--text); font-weight: 500; }
.stack-deployment-summary { color: var(--muted); font-size: .78rem; line-height: 1.4; overflow-wrap: anywhere; }
.stack-deployment--failed .stack-deployment-summary { color: var(--error); }
.stack-commit-button { border: 0; background: transparent; color: var(--interactive-primary); padding: 0; border-radius: 3px; font: inherit; font-weight: 650; box-shadow: none; white-space: nowrap; }
.stack-commit-button:hover { color: var(--interactive-primary-hover); transform: none; filter: none; }
.stack-commit-button:focus-visible { outline: 2px solid var(--accent-focus); outline-offset: 2px; }
.stack-commit-button:active { transform: translateY(1px); }
.stack-commit-button:disabled { color: var(--muted); background: var(--surface-muted); opacity: .65; cursor: not-allowed; }
@media (max-width: 720px) {
  .stack-deployment-heading { align-items: flex-start; flex-direction: column; gap: 4px; }
  .stack-deployment-meta { align-items: flex-start; flex-direction: column; gap: 4px; }
}
@media (prefers-reduced-motion: reduce) {
  .stack-deployment-heading strong { transition-duration: 0s; }
}
</style>
