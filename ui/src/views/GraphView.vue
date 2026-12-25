<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from "vue";
import { fetchGraph } from "../api/graph";
import AppActionMenu from "../components/common/AppActionMenu.vue";
import AppButton from "../components/common/AppButton.vue";
import AppNotice from "../components/common/AppNotice.vue";
import AppPanel from "../components/common/AppPanel.vue";
import AppSelect from "../components/common/AppSelect.vue";
import AppTabs from "../components/common/AppTabs.vue";
import { enumLabel, plural, t } from "../i18n";
import { copyText } from "../utils/clipboard";
import { triggerBlobDownload } from "../utils/download";
import { graphExportFileName, serializeDrawio, serializeMermaid } from "./graphExport";
import { downloadGraph } from "./graphImage";
import { buildGraph, focusLayout, mapLayout, type Point } from "./serviceGraph";
import GraphCanvas from "./GraphCanvas.vue";

const loading = ref(false);
const loadingError = ref("");
const graph = shallowRef(buildGraph([]));
const selectedName = ref("");
const mode = ref(window.innerWidth <= 760 ? "focus" : "map");
const canvas = ref<InstanceType<typeof GraphCanvas>>();
const exportMenu = ref<InstanceType<typeof AppActionMenu>>();
const moved = ref(new Map<string, Point>());
const narrow = ref(false);
const exporting = ref(false);
const exportError = ref("");
const copied = ref(false);

const exportActions = [
  { action: "png", label: "graph.downloadPng" },
  { action: "drawio", label: "graph.downloadDrawio" },
  { action: "mmd", label: "graph.downloadMermaid" },
  { action: "copy", label: "graph.copyMermaid" },
] as const;

const selected = computed(() => graph.value.services.get(selectedName.value));
const overview = computed(() => mapLayout(graph.value));
const scene = computed(() => mode.value === "focus" && selected.value
  ? focusLayout(graph.value, selected.value, narrow.value)
  : overview.value);
const exportDisabled = computed(() => exporting.value || !canvas.value || !scene.value.nodes.length);
const tabs = computed(() => [
  { value: "map", label: t("graph.map") },
  { value: "focus", label: t("graph.focus") },
]);
const options = computed(() => graph.value.sorted.map(node => ({
  value: node.name,
  label: node.name,
  searchText: [node.name, ...node.endpoints].join(" "),
})));
const groups = computed(() => [
  { label: t("graph.incoming"), names: selected.value?.incoming ?? [], direction: "incoming" },
  { label: t("graph.outgoing"), names: selected.value?.depends ?? [], direction: "outgoing" },
]);

async function loadGraph() {
  loading.value = true;
  loadingError.value = "";
  try {
    const next = buildGraph((await fetchGraph()).nodes ?? []);
    graph.value = next;
    moved.value.clear();
    if (!next.services.has(selectedName.value)) selectedName.value = next.initial?.name ?? "";
  } catch (error) {
    loadingError.value = error instanceof Error ? error.message : t("graph.loadFailed");
  } finally {
    loading.value = false;
  }
}

function select(name: string) {
  if (name === selectedName.value) {
    canvas.value?.center();
    return;
  }
  selectedName.value = name;
}

function selectNode(name: string) {
  if (name === selectedName.value && mode.value === "map") {
    mode.value = "focus";
    return;
  }
  select(name);
}

function resetLayout() {
  moved.value.clear();
  canvas.value?.reset();
}

function dismissCopyNotice() {
  copied.value = false;
  exportMenu.value?.close(true);
}

async function exportGraph(action: typeof exportActions[number]["action"]) {
  if (exportDisabled.value || !canvas.value) return;
  const snapshot = canvas.value.getExportScene();
  exporting.value = true;
  exportError.value = "";
  copied.value = false;
  try {
    switch (action) {
      case "png":
        await downloadGraph(snapshot.nodes, snapshot.edges, snapshot.width, snapshot.height);
        break;
      case "drawio":
        triggerBlobDownload(new Blob([serializeDrawio(snapshot)], { type: "application/xml;charset=utf-8" }),
          graphExportFileName(action));
        break;
      case "mmd":
        triggerBlobDownload(new Blob([serializeMermaid(snapshot)], { type: "text/plain;charset=utf-8" }),
          graphExportFileName(action));
        break;
      case "copy":
        copied.value = await copyText(serializeMermaid(snapshot));
        if (!copied.value) exportError.value = t("graph.copyFailed");
        break;
    }
  } catch (error) {
    exportError.value = action === "copy"
      ? t("graph.copyFailed")
      : t("graph.exportError", { error: error instanceof Error ? error.message : t("graph.exportFailed") });
  } finally {
    exporting.value = false;
  }
}

onMounted(loadGraph);
</script>

<template>
  <section class="services-page graph-page">
    <header class="services-header">
      <h2>{{ t('graph.title') }}</h2>
      <div class="graph-actions">
        <AppButton compact variant="secondary" :disabled="!selected" @click="resetLayout">{{ t('graph.resetLayout') }}</AppButton>
        <AppActionMenu ref="exportMenu" :label="t('graph.export')" :trigger-text="t('graph.export')" :disabled="exportDisabled">
          <template #default="{ close }">
            <button
              v-for="{ action, label } in exportActions" :key="action" type="button" :disabled="exportDisabled"
              @click="close(true); exportGraph(action)"
            >{{ t(label) }}</button>
          </template>
        </AppActionMenu>
        <AppButton compact :disabled="loading" @click="loadGraph">
          {{ loading ? t('common.loading') : t('graph.reload') }}
        </AppButton>
      </div>
    </header>
    <p v-if="exportError" role="alert" class="meta">{{ exportError }}</p>
    <AppNotice v-if="copied" floating dismissible role="status" @close="dismissCopyNotice">
      <strong>{{ t('graph.mermaidCopied') }}</strong>
    </AppNotice>
    <p v-if="loadingError" role="alert" class="meta">{{ t('graph.loadError', { error: loadingError }) }}</p>
    <p v-if="!selected && !loadingError" class="services-empty">
      {{ loading ? t('graph.loadingGraph') : t('graph.noServices') }}
    </p>

    <template v-if="selected">
      <div class="graph-tools">
        <AppTabs v-model="mode" :tabs="tabs" :label="t('graph.mode')" density="compact" />
        <AppSelect
          class="graph-search"
          :model-value="selectedName"
          :options="options"
          :label="t('graph.search')"
          :search-label="t('graph.search')"
          :search-placeholder="t('graph.search')"
          :selection-label="t('graph.search')"
          searchable
          @update:model-value="select"
        />
      </div>
      <div class="graph-workspace">
        <GraphCanvas
          ref="canvas"
          :scene="scene"
          :focus="mode === 'focus'"
          :selected="selected"
          :moved="moved"
          @select="selectNode"
          @move="(name, point) => moved.set(name, point)"
          @narrow="narrow = $event"
        />
        <AppPanel :key="selectedName" class="graph-inspector">
          <section aria-live="polite">
            <h3>{{ selected.name }}</h3>
            <span class="meta">{{ enumLabel('serviceTypes', selected.kind) }}</span>
          </section>
          <section v-if="selected.endpoints.length">
            <h4>{{ t('graph.addresses') }}</h4>
            <div v-for="endpoint in selected.endpoints" :key="endpoint" class="meta">{{ endpoint }}</div>
          </section>
          <section v-for="group in groups" :key="group.direction">
            <h4 :class="group.direction">{{ group.label }} · {{ group.names.length }}</h4>
            <button v-for="name in group.names" :key="name" type="button" class="peer" @click="select(name)">
              {{ name }}
            </button>
          </section>
          <section class="meta">{{ t('graph.inferenceHint') }}</section>
        </AppPanel>
      </div>
      <div class="meta">
        {{ plural('graph.nodeCount', scene.nodes.length) }} · {{ plural('graph.edgeCount', scene.edges.length) }}
      </div>
    </template>
  </section>
</template>

<style scoped>
.graph-page {
  --incoming: color-mix(in srgb, var(--accent-strong) 42%, #bc58bd);
  --outgoing: var(--accent-strong);
  grid-template-columns: minmax(0, 1fr);
  min-width: 0;
  container-type: inline-size;
}
.graph-actions, .graph-tools {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.graph-actions :deep(button) { font-size: .85rem; }
.graph-search { margin-left: auto; width: min(320px, 100%); }
.graph-workspace {
  display: grid;
  grid-template-columns: minmax(0, 1fr) clamp(248px, 24%, 330px);
  gap: 12px;
  --canvas-height: max(440px, calc(100dvh - 276px));
}
.graph-inspector {
  max-height: var(--canvas-height);
  overflow: auto;
  overflow-wrap: anywhere;
}
.graph-inspector section { padding: 14px; border-bottom: 1px solid var(--line); }
.graph-inspector h3 { font-size: 1rem; margin: 0 0 6px; }
.graph-inspector h4 { font-size: .88rem; margin: 0 0 6px; }
.incoming { color: var(--incoming); }
.outgoing { color: var(--outgoing); }
.peer {
  width: 100%;
  display: block;
  padding: 9px 0;
  border: none;
  border-radius: 0;
  font: inherit;
  font-size: .875rem;
  color: var(--text);
  background: transparent;
  text-align: left;
  overflow-wrap: anywhere;
}
.peer + .peer { border-top: 1px solid var(--line); }
.peer:hover, .peer:focus-visible { color: var(--accent-strong); transform: none; }
@container (max-width: 880px) {
  .graph-workspace { grid-template-columns: minmax(0, 1fr); --canvas-height: clamp(370px, 60dvh, 640px); }
  .graph-inspector { max-height: none; }
}
@container (max-width: 580px) {
  .graph-search { width: 100%; }
  .graph-actions :deep(button) { padding: 8px; }
  .graph-actions { position: relative; }
  .graph-actions :deep(.app-action-menu) { position: static; }
}
</style>
