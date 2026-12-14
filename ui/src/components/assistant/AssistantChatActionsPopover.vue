<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

import type { AssistantChatSummary } from "../../api/types";
import AssistantChatActions from "./AssistantChatActions.vue";
import AssistantChatTitleEditor from "./AssistantChatTitleEditor.vue";

const props = defineProps<{
  open: boolean;
  chat: AssistantChatSummary;
  anchor: HTMLElement | null;
  shareSupported: boolean;
  shareFailed: boolean;
  generatingPostmortem?: boolean;
  postmortemError?: string;
}>();
const emit = defineEmits<{
  close: [];
  share: [];
  generatePostmortem: [];
  editingChange: [editing: boolean];
}>();

const panel = ref<HTMLElement | null>(null);
const titleEditor = ref<InstanceType<typeof AssistantChatTitleEditor> | null>(null);
const editingTitle = ref(false);
const renamePending = ref(false);
const position = ref({ top: "8px", left: "8px" });
let returnFocus: HTMLElement | null = null;

function updatePosition(): void {
  const anchor = props.anchor;
  const currentPanel = panel.value;
  if (!anchor || !currentPanel) return;

  const gap = 6;
  const margin = 8;
  const anchorRect = anchor.getBoundingClientRect();
  const panelRect = currentPanel.getBoundingClientRect();
  const width = panelRect.width || 312;
  const height = panelRect.height;
  const left = Math.min(
    Math.max(margin, anchorRect.right - width),
    Math.max(margin, window.innerWidth - width - margin),
  );
  const below = window.innerHeight - anchorRect.bottom - margin;
  const top = below >= height + gap
    ? anchorRect.bottom + gap
    : Math.max(margin, anchorRect.top - height - gap);

  position.value = { top: `${top}px`, left: `${left}px` };
}

function close(): void {
  if (props.open && !renamePending.value) emit("close");
}

function setEditingTitle(editing: boolean): void {
  editingTitle.value = editing;
  emit("editingChange", editing);
}

function cancelTitleEditing(): void {
  titleEditor.value?.cancelEditing();
}

defineExpose({ cancelTitleEditing });

function onPointerDown(event: PointerEvent): void {
  const target = event.target as Node;
  if (!panel.value?.contains(target) && !props.anchor?.contains(target)) close();
}

function onKeydown(event: KeyboardEvent): void {
  if (!props.open) return;
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopImmediatePropagation();
    if (editingTitle.value) {
      titleEditor.value?.cancelEditing();
      return;
    }
    close();
    return;
  }
  if (event.key === "Tab") {
    const actions = [...(panel.value?.querySelectorAll<HTMLElement>("button:not(:disabled), input:not(:disabled), a[href]") ?? [])];
    const first = actions[0];
    const last = actions.at(-1);
    if (!first || !last) return;
    if (!panel.value?.contains(document.activeElement)) {
      event.preventDefault();
      first.focus();
    } else if (event.shiftKey && (document.activeElement === panel.value || document.activeElement === first)) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  }
}

function onViewportChange(event: Event): void {
  if (event.type === "scroll" && event.target instanceof Node && panel.value?.contains(event.target)) return;
  close();
}

watch(() => props.open, async (open) => {
  if (!open) {
    const target = returnFocus;
    returnFocus = null;
    if (target?.isConnected) await nextTick(() => target.isConnected && target.focus());
    return;
  }

  returnFocus = props.anchor;
  await nextTick();
  updatePosition();
  panel.value?.focus();
}, { immediate: true });

onMounted(() => {
  document.addEventListener("pointerdown", onPointerDown, true);
  document.addEventListener("keydown", onKeydown, true);
  window.addEventListener("scroll", onViewportChange, true);
  window.addEventListener("resize", onViewportChange);
});

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", onPointerDown, true);
  document.removeEventListener("keydown", onKeydown, true);
  window.removeEventListener("scroll", onViewportChange, true);
  window.removeEventListener("resize", onViewportChange);
  if (returnFocus?.isConnected) returnFocus.focus();
});
</script>

<template>
  <Teleport to="body">
    <section
      v-if="open"
      ref="panel"
      class="assistant-chat-actions-popover"
      role="dialog"
      aria-modal="false"
      aria-labelledby="assistant-chat-actions-popover-title"
      tabindex="-1"
      :style="position"
    >
      <AssistantChatTitleEditor
        ref="titleEditor"
        :chat="chat"
        title-id="assistant-chat-actions-popover-title"
        @editing-change="setEditingTitle"
        @pending-change="renamePending = $event"
      />
      <AssistantChatActions
        :chat="chat"
        :share-supported="shareSupported"
        :share-failed="shareFailed"
        :generating-postmortem="generatingPostmortem"
        :postmortem-error="postmortemError"
        @share="emit('share')"
        @generate-postmortem="emit('generatePostmortem')"
      />
    </section>
  </Teleport>
</template>

<style scoped>
.assistant-chat-actions-popover {
  position: fixed;
  z-index: 90;
  width: 312px;
  max-width: calc(100vw - 16px);
  border: 1px solid var(--border-default);
  border-radius: 8px;
  background: var(--surface-elevated);
  box-shadow: var(--shadow-popover);
  padding: 14px;
}

.assistant-chat-actions-popover:focus {
  outline: none;
}

:deep(.assistant-chat-title-editor) {
  margin-bottom: 14px;
}
</style>
