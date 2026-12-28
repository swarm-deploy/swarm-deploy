<script setup lang="ts">
import { t } from "../../i18n";
import yaml from "@speed-highlight/core/languages/yaml.js";
import { tokenizeWith } from "@speed-highlight/core/tokenize";
import { computed, ref, watch } from "vue";

import { AppModal, AppTabList } from "@swarm-deploy/uikit/source";
import { useOverviewStore } from "../../stores/overview";
import DeploymentIcon from "./DeploymentIcon.vue";

type ManifestTab = "desired" | "live";

const overviewStore = useOverviewStore();
const activeTab = ref<ManifestTab>("desired");
const tabs = [
  { value: "desired", label: t("stack.desired"), id: "desired-manifest-tab", panelId: "stack-manifest-panel" },
  { value: "live", label: t("stack.live"), id: "live-manifest-tab", panelId: "stack-manifest-panel" },
] as const;

const composeFile = computed(() => overviewStore.stackManifestComposeFile || t("common.notApplicable"));
const desiredManifest = computed(() => overviewStore.stackManifestDesired);
const liveManifest = computed(() => overviewStore.stackManifestLive);
const desiredManifestHtml = computed(() => highlightManifest(desiredManifest.value));
const liveManifestHtml = computed(() => highlightManifest(liveManifest.value));
const activeManifest = computed(() => (activeTab.value === "desired" ? desiredManifest.value : liveManifest.value));
const activeManifestHtml = computed(() =>
  activeTab.value === "desired" ? desiredManifestHtml.value : liveManifestHtml.value,
);
const activeManifestLabel = computed(() =>
  activeTab.value === "desired" ? t("stack.desiredYaml") : t("stack.liveYaml"),
);
const activeManifestEmptyMessage = computed(() =>
  activeTab.value === "desired" ? t("stack.desiredEmpty") : t("stack.liveEmpty"),
);

function escapeHtml(value: string) {
  return value.replaceAll("&", "&#38;").replaceAll("<", "&lt;").replaceAll(">", "&gt;");
}

function highlightManifest(manifest: string) {
  if (!manifest.trim()) {
    return "";
  }

  let highlighted = "";
  tokenizeWith(manifest, yaml, (text, token) => {
    const escapedText = escapeHtml(text);
    highlighted += token ? `<span class="shj-syn-${token}">${escapedText}</span>` : escapedText;
  });

  const lineCount = manifest.split(/\r\n|\r|\n/).length;
  const lineNumbers = "<div></div>".repeat(lineCount);
  return `<div><div class="shj-numbers" aria-hidden="true">${lineNumbers}</div><div>${highlighted}</div></div>`;
}

function setActiveTab(tab: string) {
  if (tab !== "desired" && tab !== "live") return;
  activeTab.value = tab;
}

function closeStackManifestModal() {
  overviewStore.closeStackManifestModal();
}

watch(
  () => overviewStore.stackManifestModalOpen,
  (modalOpen) => {
    if (modalOpen) {
      activeTab.value = "desired";
    }
  },
);
</script>

<template>
  <AppModal
    :close-label="t('common.closeModal')"
    :open="overviewStore.stackManifestModalOpen"
    labelledby="stack-manifest-title"
    keep-mounted
    card-class="manifest-modal-card"
    @close="closeStackManifestModal"
  >
    <template #title>
      <h2 id="stack-manifest-title">{{ t('stack.manifestComparisonTitle') }}</h2>
    </template>

    <div class="modal-body">
      <div class="manifest-source">
        <DeploymentIcon name="config" />
        <span>{{ t('stack.composeSource', { path: composeFile }) }}</span>
      </div>
      <p v-if="overviewStore.stackManifestLoading" class="meta">{{ t('stack.loadingManifest') }}</p>
      <p v-else-if="overviewStore.stackManifestError" class="meta">
        {{ t('stack.manifestError', { error: overviewStore.stackManifestError }) }}
      </p>
      <template v-else>
        <AppTabList
          class="manifest-tabs"
          :model-value="activeTab"
          :tabs="tabs"
          :label="t('stack.manifestTabs')"
          @update:model-value="setActiveTab"
        />

        <div
          id="stack-manifest-panel"
          class="manifest-viewer"
          role="tabpanel"
          :aria-labelledby="`${activeTab}-manifest-tab`"
        >
          <p v-if="activeManifest.trim().length === 0" class="meta">{{ activeManifestEmptyMessage }}</p>
          <div
            v-else
            class="manifest-code shj-lang-yaml shj-block"
            :aria-label="activeManifestLabel"
            v-html="activeManifestHtml"
          />
        </div>
      </template>
    </div>
  </AppModal>
</template>

<style scoped>
.manifest-source { display: flex; align-items: flex-start; gap: 7px; min-width: 0; color: var(--muted); font-size: .82rem; }
.manifest-source :deep(svg) { width: 16px; height: 16px; margin-top: 1px; }
.manifest-source span { min-width: 0; overflow-wrap: anywhere; }
</style>
