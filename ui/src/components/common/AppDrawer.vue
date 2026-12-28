<script setup lang="ts">
import { computed, ref, watch } from "vue";

import { t } from "../../i18n";
import { useDialog } from "../../composables/useDialog";

const props = withDefaults(defineProps<{
  open: boolean;
  labelledby: string;
  panelClass?: string | Record<string, boolean> | (string | Record<string, boolean>)[];
  headerClass?: string;
  closeLabel?: string;
  closeDisabled?: boolean;
  closeOnEscape?: boolean;
  keepMounted?: boolean;
  busy?: boolean;
  initialFocus?: string;
  openedByHold?: boolean;
  mobileViewportEdge?: boolean;
  mobileFullscreen?: boolean;
  showClose?: boolean;
}>(), {
  closeLabel: t("common.closeModal"),
  closeOnEscape: true,
  showClose: true,
});

const emit = defineEmits<{ close: []; escape: [event: KeyboardEvent] }>();
const dragOffset = ref(0);
const dragging = ref(false);
const backdropOpacity = computed(() => Math.max(0.35, 1 - dragOffset.value / 320));

const DRAG_CLOSE_DISTANCE = 80;
const DRAG_CLOSE_VELOCITY = 0.5;
const DRAG_FLICK_MIN_DISTANCE = 24;

let dragStartY = 0;
let dragStartedAt = 0;

const { close, closeButton, dialog, forgetReturnFocus, inactive } = useDialog({
  open: () => props.open,
  closeDisabled: () => props.closeDisabled ?? false,
  closeOnEscape: () => props.closeOnEscape,
  initialFocus: () => props.openedByHold ? ".app-drawer-title h2[tabindex]" : props.initialFocus,
  onClose: () => emit("close"),
  onEscape: (event) => emit("escape", event),
});

function resetDrag(): void {
  dragging.value = false;
  dragOffset.value = 0;
}

function startDrag(event: PointerEvent): void {
  if (props.closeDisabled || !event.isPrimary || event.button !== 0) return;
  event.preventDefault();
  dragStartY = event.clientY;
  dragStartedAt = Date.now();
  dragOffset.value = 0;
  dragging.value = true;
  (event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);
}

function moveDrag(event: PointerEvent): void {
  if (!dragging.value || !event.isPrimary) return;
  dragOffset.value = Math.max(0, event.clientY - dragStartY);
}

function finishDrag(event: PointerEvent): void {
  if (!dragging.value || !event.isPrimary) return;

  const distance = Math.max(dragOffset.value, event.clientY - dragStartY, 0);
  const elapsed = Math.max(Date.now() - dragStartedAt, 1);
  const velocity = distance / elapsed;
  dragging.value = false;

  if (
    distance >= DRAG_CLOSE_DISTANCE ||
    (distance >= DRAG_FLICK_MIN_DISTANCE && velocity >= DRAG_CLOSE_VELOCITY)
  ) {
    resetDrag();
    close();
    return;
  }

  dragOffset.value = 0;
}

watch(() => props.open, (open) => {
  if (!open) resetDrag();
  // A touch hold has no button to restore. Avoid refocusing a previous input or row.
  if (open && props.openedByHold) forgetReturnFocus();
}, { immediate: true });

defineExpose({ forgetReturnFocus });
</script>

<template>
  <div
    v-if="open || keepMounted"
    class="app-drawer-layer"
    :class="{
      hidden: !open,
      'app-drawer-layer--mobile-viewport-edge': mobileViewportEdge,
      'app-drawer-layer--mobile-fullscreen': mobileFullscreen,
    }"
    :aria-hidden="!open || inactive"
    :inert="inactive || undefined"
  >
    <div class="app-drawer-backdrop" :style="{ opacity: backdropOpacity }" @click="close" />
    <section
      ref="dialog"
      class="app-drawer-panel"
      :class="[panelClass, { 'app-drawer-panel--dragging': dragging, 'app-drawer-panel--held': openedByHold }]"
      :style="{ transform: `translate3d(0, ${dragOffset}px, 0)` }"
      role="dialog"
      aria-modal="true"
      :aria-labelledby="labelledby"
      :aria-busy="busy"
      tabindex="-1"
    >
      <div
        class="app-drawer-drag-zone"
        aria-hidden="true"
        @pointerdown="startDrag"
        @pointermove="moveDrag"
        @pointerup="finishDrag"
        @pointercancel="resetDrag"
      >
        <span class="app-drawer-handle" />
      </div>
      <header class="app-drawer-header" :class="headerClass">
        <div class="app-drawer-title"><slot name="title" /></div>
        <div v-if="$slots.actions" class="app-drawer-header-actions"><slot name="actions" /></div>
        <button
          v-if="showClose"
          ref="closeButton"
          class="app-drawer-close"
          type="button"
          :aria-label="closeLabel"
          :disabled="closeDisabled"
          @click="close"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" aria-hidden="true">
            <path d="m7 7 10 10M17 7 7 17" />
          </svg>
        </button>
      </header>
      <div class="app-drawer-body"><slot /></div>
      <footer v-if="$slots.footer" class="app-drawer-footer"><slot name="footer" /></footer>
    </section>
  </div>
</template>

<style scoped>
.app-drawer-layer {
  position: fixed;
  z-index: 40;
  inset: 0;
}

.app-drawer-backdrop {
  position: absolute;
  inset: 0;
  background: var(--backdrop-soft);
  -webkit-backdrop-filter: blur(1px);
  backdrop-filter: blur(1px);
  transition: opacity 160ms ease-out;
}

.app-drawer-panel--held:focus {
  outline: none;
}

.app-drawer-panel {
  position: absolute;
  inset: 0 0 0 auto;
  display: flex;
  width: min(560px, 96vw);
  height: 100dvh;
  min-width: 0;
  flex-direction: column;
  overflow: hidden;
  overscroll-behavior: contain;
  border-left: 1px solid var(--line);
  background: var(--surface-modal);
  box-shadow: var(--shadow-popover);
  transition: transform 180ms ease-out;
}

.app-drawer-drag-zone {
  display: none;
}

.app-drawer-header {
  min-height: 64px;
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 12px;
  border-bottom: 1px solid var(--line);
  padding: 12px 14px 12px 18px;
}

.app-drawer-title {
  min-width: 0;
  flex: 1 1 auto;
}

.app-drawer-title :deep(h2) {
  margin: 0;
  font-size: 1rem;
}

.app-drawer-header-actions {
  min-width: 0;
  flex: 0 1 auto;
}

.app-drawer-close {
  width: 36px;
  height: 36px;
  display: grid;
  flex: 0 0 auto;
  place-items: center;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--muted);
  padding: 0;
  transform: none;
  filter: none;
}

.app-drawer-close svg {
  width: 22px;
  height: 22px;
}

.app-drawer-close:hover:not(:disabled) {
  background: var(--surface-hover-strong);
  color: var(--text);
  transform: none;
  filter: none;
}

.app-drawer-close:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 2px;
}

.app-drawer-close:disabled {
  opacity: .5;
  cursor: not-allowed;
}

.app-drawer-body {
  min-height: 0;
  flex: 0 1 auto;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.app-drawer-body :deep(.app-drawer-action-list) {
  display: grid;
  padding: 4px 8px max(8px, env(safe-area-inset-bottom));
}

.app-drawer-body :deep(.app-drawer-action-list > button) {
  display: flex;
  align-items: center;
  gap: 12px;
  min-height: 48px;
  padding: 10px 12px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--text);
  font-size: .95rem;
  text-align: left;
}

.app-drawer-body :deep(.app-drawer-action-list > button:hover) { background: var(--surface-hover); }
.app-drawer-body :deep(.app-drawer-action-list > button:focus-visible) { outline: 2px solid var(--accent-focus); }

.app-drawer-footer {
  flex: 0 0 auto;
  border-top: 1px solid var(--line);
  padding: 14px 18px max(14px, env(safe-area-inset-bottom));
  background: var(--surface-modal);
}

@media (max-width: 650px) {
  .app-drawer-layer {
    inset: 0 0 var(--mobile-navigation-height);
  }

  .app-drawer-layer--mobile-viewport-edge,
  .app-drawer-layer--mobile-fullscreen {
    inset: 0;
  }

  .app-drawer-panel {
    inset: auto 0 0;
    width: 100vw;
    height: auto;
    max-height: calc(100dvh - var(--mobile-navigation-height) - 16px);
    border: 1px solid var(--line);
    border-width: 1px 0 0;
    border-radius: 14px 14px 0 0;
  }

  .app-drawer-panel--dragging {
    transition: none;
    user-select: none;
    will-change: transform;
  }

  .app-drawer-drag-zone {
    height: 28px;
    display: grid;
    flex: 0 0 auto;
    place-items: center;
    cursor: grab;
    touch-action: none;
  }

  .app-drawer-panel--dragging .app-drawer-drag-zone {
    cursor: grabbing;
  }

  .app-drawer-layer--mobile-fullscreen .app-drawer-panel {
    inset: 0;
    height: 100dvh;
    max-height: 100dvh;
    border-width: 0;
    border-radius: 0;
  }

  .app-drawer-layer--mobile-fullscreen .app-drawer-drag-zone {
    display: none;
  }

  .app-drawer-handle {
    width: 42px;
    height: 4px;
    border-radius: 999px;
    background: var(--border-strong);
  }

  .app-drawer-body {
    flex: 1 1 auto;
  }

  .app-drawer-header {
    min-height: 54px;
    padding: 8px 12px 9px;
  }

  .app-drawer-footer {
    padding: 12px 12px max(12px, env(safe-area-inset-bottom));
  }
}

</style>
