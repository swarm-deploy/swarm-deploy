<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from "vue";
import { fetchGraph } from "../api/graph";
import AppButton from "../components/common/AppButton.vue";
import AppPanel from "../components/common/AppPanel.vue";
import AppSelect from "../components/common/AppSelect.vue";
import AppTabs from "../components/common/AppTabs.vue";
import { enumLabel, plural, t } from "../i18n";
import { buildGraph, focusLayout, mapLayout, type Point } from "./serviceGraph";
import GraphCanvas from "./GraphCanvas.vue";

const loading = ref(false);
const loadingError = ref("");
const graph = shallowRef(buildGraph([]));
const selectedName = ref("");
const mode = ref(window.innerWidth <= 760 ? "focus" : "map");
const history = ref<string[]>([]);
const index = ref(-1);
const canvas = ref<InstanceType<typeof GraphCanvas>>();
const moved = ref(new Map<string, Point>());
const narrow = ref(false);

const selected = computed(() => graph.value.services.get(selectedName.value));
const overview = computed(() => mapLayout(graph.value));
const scene = computed(() => mode.value === "focus" && selected.value
  ? focusLayout(graph.value, selected.value, narrow.value)
  : overview.value);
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
    history.value = selectedName.value ? [selectedName.value] : [];
    index.value = history.value.length - 1;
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
  history.value.splice(index.value + 1);
  history.value.push(name);
  index.value = history.value.length - 1;
}

function selectNode(name: string) {
  if (name === selectedName.value && mode.value === "map") {
    mode.value = "focus";
    return;
  }
  select(name);
}

function navigate(delta: number) {
  index.value += delta;
  selectedName.value = history.value[index.value];
}

function resetLayout() {
  moved.value.clear();
  canvas.value?.reset();
}

onMounted(loadGraph);
</script>

<template>
  <section class="services-page graph-page">
    <header class="services-header">
      <h2>{{ t('graph.title') }}</h2>
      <div class="graph-actions">
        <AppButton compact variant="secondary" :disabled="!selected" @click="resetLayout">{{ t('graph.resetLayout') }}</AppButton>
        <AppButton compact variant="secondary" :disabled="!selected || canvas?.exporting" @click="canvas?.download()">
          {{ canvas?.exporting ? t('graph.downloading') : t('graph.downloadPng') }}
        </AppButton>
        <AppButton compact :disabled="loading" @click="loadGraph">
          {{ loading ? t('common.loading') : t('graph.reload') }}
        </AppButton>
      </div>
    </header>
    <p v-if="loadingError" role="alert" class="meta">{{ t('graph.loadError', { error: loadingError }) }}</p>
    <p v-if="!selected && !loadingError" class="services-empty">
      {{ loading ? t('graph.loadingGraph') : t('graph.noServices') }}
    </p>

    <template v-if="selected">
      <div class="graph-tools">
        <AppTabs v-model="mode" :tabs="tabs" :label="t('graph.mode')" density="compact" />
        <div class="graph-actions">
          <AppButton compact variant="secondary" :disabled="index <= 0" :aria-label="t('graph.back')" @click="navigate(-1)">‹</AppButton>
          <AppButton compact variant="secondary" :disabled="index >= history.length - 1" :aria-label="t('graph.forward')" @click="navigate(1)">›</AppButton>
        </div>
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
      <div class="meta graph-summary">
        {{ plural('graph.nodeCount', scene.nodes.length) }} · {{ plural('graph.edgeCount', scene.edges.length) }}
        <span>{{ t('graph.description') }}</span>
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
.services-header, .graph-actions, .graph-tools, .graph-summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.graph-actions :deep(button) { font-size: .85rem; }
.graph-tools .graph-actions :deep(button) { font-size: 1.25rem; line-height: 1; }
.graph-search { margin-left: auto; width: min(320px, 100%); }
.graph-summary { justify-content: space-between; }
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
  .graph-tools { justify-content: space-between; }
  .services-header .graph-actions :deep(button) { padding: 8px; }
}
</style>
