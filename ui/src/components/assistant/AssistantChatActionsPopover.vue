<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

import type { AssistantChatSummary } from "../../api/types";
import AssistantChatActions from "./AssistantChatActions.vue";

const props = defineProps<{
  open: boolean;
  chat: AssistantChatSummary;
  anchor: HTMLElement | null;
  shareSupported: boolean;
  shareFailed: boolean;
  generatingPostmortem?: boolean;
  postmortemError?: string;
}>();
const emit = defineEmits<{ close: []; rename: []; share: []; generatePostmortem: [] }>();

const panel = ref<HTMLElement | null>(null);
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
  if (props.open) emit("close");
}

function onPointerDown(event: PointerEvent): void {
  const target = event.target as Node;
  if (!panel.value?.contains(target) && !props.anchor?.contains(target)) close();
}

function onKeydown(event: KeyboardEvent): void {
  if (!props.open) return;
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopImmediatePropagation();
    close();
    return;
  }
  if (event.key === "Tab") {
    const actions = [...(panel.value?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? [])];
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

function onViewportChange(): void {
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
      <h2 id="assistant-chat-actions-popover-title" :title="chat.title">{{ chat.title }}</h2>
      <AssistantChatActions
        :chat="chat"
        :share-supported="shareSupported"
        :share-failed="shareFailed"
        :generating-postmortem="generatingPostmortem"
        :postmortem-error="postmortemError"
        @rename="emit('rename')"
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

.assistant-chat-actions-popover h2 {
  margin: 0 0 14px;
  overflow: hidden;
  color: var(--text);
  font-size: 0.92rem;
  font-weight: 650;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
