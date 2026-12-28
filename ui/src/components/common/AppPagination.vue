<script setup lang="ts" generic="T, Q, M = undefined">
import { formatNumber, t } from "../../i18n";
import { onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { AppPagination as PaginationControls } from "@swarm-deploy/uikit/source";

defineOptions({ inheritAttrs: false });
const props = defineProps<{
  label: string;
  query: Q;
  loadPage: (query: Q, cursor?: string) => Promise<{ items: T[]; nextCursor?: string; metadata?: M }>;
  hideWhenEmpty?: boolean;
}>();
defineSlots<{
  default(props: { items: T[]; loading: boolean; error: string; errorCause: unknown; metadata: M | undefined; retry: () => void }): unknown;
}>();

const items = shallowRef<T[]>([]);
const page = ref(0);
const loading = ref(false);
const error = ref("");
const errorCause = shallowRef<unknown>();
const metadata = shallowRef<M>();
const nextCursor = ref<string>();
let cursors: (string | undefined)[] = [undefined];
let target: { index: number; cursor?: string } = { index: 0 };
let requestId = 0;

async function load(index: number, cursor?: string) {
  const current = ++requestId;
  target = { index, cursor };
  loading.value = true;
  error.value = "";
  errorCause.value = undefined;
  try {
    const result = await props.loadPage(props.query, cursor);
    if (requestId !== current) return;
    items.value = result.items;
    metadata.value = result.metadata;
    nextCursor.value = result.nextCursor;
    page.value = index;
    cursors[index] = cursor;
    cursors.length = index + 1;
  } catch (reason) {
    if (requestId !== current) return;
    errorCause.value = reason;
    error.value = reason instanceof Error && reason.message ? reason.message : t("common.requestFailed");
  } finally {
    if (requestId === current) loading.value = false;
  }
}

function retry() {
  if (!loading.value) void load(target.index, target.cursor);
}

watch(() => props.query, () => {
  items.value = [];
  metadata.value = undefined;
  nextCursor.value = undefined;
  page.value = 0;
  cursors = [undefined];
  void load(0);
}, { immediate: true });
onBeforeUnmount(() => { requestId++; });
</script>

<template>
  <slot :items="items" :loading="loading" :error="error" :error-cause="errorCause" :metadata="metadata" :retry="retry" />
  <PaginationControls
    v-if="!hideWhenEmpty || items.length > 0 || page > 0 || nextCursor"
    v-bind="$attrs"
    :label="label"
    :page-label="t('common.pageNumber', { page: formatNumber(page + 1) })"
    :previous-label="t('common.previous')"
    :next-label="t('common.next')"
    :has-previous="page > 0"
    :has-next="!!nextCursor"
    :loading="loading"
    @previous="load(page - 1, cursors[page - 1])"
    @next="load(page + 1, nextCursor)"
  />
</template>
