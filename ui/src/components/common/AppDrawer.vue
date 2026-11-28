<script setup lang="ts">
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
}>(), {
  closeLabel: t("common.closeModal"),
  closeOnEscape: true,
});

const emit = defineEmits<{ close: []; escape: [event: KeyboardEvent] }>();
const { close, closeButton, dialog, forgetReturnFocus, inactive } = useDialog({
  open: () => props.open,
  closeDisabled: () => props.closeDisabled ?? false,
  closeOnEscape: () => props.closeOnEscape,
  initialFocus: () => props.initialFocus,
  onClose: () => emit("close"),
  onEscape: (event) => emit("escape", event),
});

defineExpose({ forgetReturnFocus });
</script>

<template>
  <div
    v-if="open || keepMounted"
    class="app-drawer-layer"
    :class="{ hidden: !open }"
    :aria-hidden="!open || inactive"
    :inert="inactive || undefined"
  >
    <div class="app-drawer-backdrop" @click="close" />
    <section
      ref="dialog"
      class="app-drawer-panel"
      :class="panelClass"
      role="dialog"
      aria-modal="true"
      :aria-labelledby="labelledby"
      :aria-busy="busy"
      tabindex="-1"
    >
      <span class="app-drawer-handle" aria-hidden="true" />
      <header class="app-drawer-header" :class="headerClass">
        <div class="app-drawer-title"><slot name="title" /></div>
        <div v-if="$slots.actions" class="app-drawer-header-actions"><slot name="actions" /></div>
        <button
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
  -webkit-backdrop-filter: blur(5px);
  backdrop-filter: blur(5px);
}

.app-drawer-panel {
  position: absolute;
  inset: 0 0 0 auto;
  display: flex;
  width: min(480px, 100vw);
  height: 100dvh;
  min-width: 0;
  flex-direction: column;
  overflow: hidden;
  overscroll-behavior: contain;
  border-left: 1px solid var(--line);
  background: var(--surface-modal);
  box-shadow: var(--shadow-popover);
}

.app-drawer-handle {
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
  flex: 1 1 auto;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.app-drawer-footer {
  flex: 0 0 auto;
  border-top: 1px solid var(--line);
  padding: 14px 18px max(14px, env(safe-area-inset-bottom));
  background: var(--surface-modal);
}

@media (max-width: 650px) {
  .app-drawer-panel {
    inset: auto 0 0;
    width: 100vw;
    height: auto;
    max-height: calc(100dvh - 16px);
    border: 1px solid var(--line);
    border-width: 1px 0 0;
    border-radius: 14px 14px 0 0;
  }

  .app-drawer-handle {
    width: 42px;
    height: 4px;
    display: block;
    flex: 0 0 auto;
    margin: 9px auto 0;
    border-radius: 999px;
    background: var(--border-strong);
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
