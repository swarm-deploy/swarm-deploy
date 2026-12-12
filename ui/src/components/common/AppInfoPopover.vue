<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";

const props = withDefaults(defineProps<{
  id: string;
  label: string;
  compact?: boolean;
  handleEscape?: boolean;
}>(), {
  compact: false,
  handleEscape: true,
});

const emit = defineEmits<{ openChange: [open: boolean] }>();
const root = ref<HTMLElement | null>(null);
const open = ref(false);
const pinned = ref(false);

function setOpen(value: boolean): void {
  if (open.value === value) return;
  open.value = value;
  emit("openChange", value);
}

function close(): void {
  pinned.value = false;
  setOpen(false);
}

function show(event: PointerEvent): void {
  if (event.pointerType === "mouse" && !pinned.value) setOpen(true);
}

function hide(event: PointerEvent): void {
  if (event.pointerType === "mouse" && !pinned.value) setOpen(false);
}

function toggle(): void {
  if (open.value && pinned.value) close();
  else { pinned.value = true; setOpen(true); }
}

function onPointerDown(event: PointerEvent): void {
  if (open.value && !root.value?.contains(event.target as Node)) close();
}

function onKeyDown(event: KeyboardEvent): void {
  if (!props.handleEscape || !open.value || event.key !== "Escape") return;
  event.preventDefault();
  event.stopPropagation();
  close();
}

onMounted(() => {
  document.addEventListener("pointerdown", onPointerDown);
  document.addEventListener("keydown", onKeyDown);
});
onUnmounted(() => {
  document.removeEventListener("pointerdown", onPointerDown);
  document.removeEventListener("keydown", onKeyDown);
});

defineExpose({ close });
</script>

<template>
  <span
    ref="root"
    class="app-info-popover"
    :class="{ 'app-info-popover--compact': compact }"
    @pointerenter="show"
    @pointerleave="hide"
  >
    <button
      type="button"
      class="app-info-popover-trigger"
      :aria-label="label"
      :aria-expanded="open"
      :aria-describedby="open ? id : undefined"
      @click.stop="toggle"
    >
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="12" r="9" /><path d="M12 11v5M12 8h.01" stroke-linecap="round" /></svg>
    </button>
    <span v-if="open" :id="id" class="app-info-popover-content" role="tooltip"><slot /></span>
  </span>
</template>

<style scoped>
.app-info-popover { position: relative; display: inline-flex; flex: 0 0 auto; vertical-align: middle; }
.app-info-popover-trigger { display: inline-flex; align-items: center; justify-content: center; width: 25px; height: 25px; padding: 2px; border: 0; border-radius: 50%; background: transparent; color: var(--muted); cursor: help; }
.app-info-popover-trigger svg { width: 20px; height: 20px; }
.app-info-popover-trigger:hover, .app-info-popover-trigger[aria-expanded="true"] { color: var(--text); transform: none; filter: none; }
.app-info-popover-trigger:focus-visible { outline: 2px solid var(--interactive-primary); outline-offset: 2px; }
.app-info-popover-content { position: absolute; z-index: 20; top: -8px; left: calc(100% + 12px); box-sizing: border-box; width: min(325px, calc(100vw - 52px)); padding: 11px 13px; border: 1px solid var(--border-default); border-radius: 8px; background: var(--surface-elevated); box-shadow: var(--shadow-popover); color: var(--text); font-size: .82rem; font-weight: 400; line-height: 1.5; white-space: normal; overflow-wrap: anywhere; }
.app-info-popover-content::before { content: ""; position: absolute; left: -6px; top: 15px; width: 9px; height: 9px; border-bottom: 1px solid var(--border-default); border-left: 1px solid var(--border-default); background: var(--surface-elevated); transform: rotate(45deg); }
.app-info-popover--compact .app-info-popover-trigger { width: 17px; height: 17px; padding: 0; }
.app-info-popover--compact .app-info-popover-trigger svg { width: 15px; height: 15px; }
.app-info-popover--compact .app-info-popover-content { top: 50%; left: calc(100% + 8px); width: min(280px, calc(100vw - 170px)); padding: 6px 9px; font-size: .78rem; line-height: 1.3; transform: translateY(-50%); }
.app-info-popover--compact .app-info-popover-content::before { display: none; }
@media (max-width: 700px) {
  .app-info-popover:not(.app-info-popover--compact) .app-info-popover-content { top: calc(100% + 8px); left: 0; width: min(315px, calc(100vw - 44px)); }
  .app-info-popover:not(.app-info-popover--compact) .app-info-popover-content::before { display: none; }
}
</style>
