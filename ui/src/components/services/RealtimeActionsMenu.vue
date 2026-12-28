<script setup lang="ts">
import { onMounted, ref } from "vue";
import { t } from "../../i18n";
import AppDrawer from "../common/AppDrawer.vue";

const props = defineProps<{ mobile: boolean; title: string; trigger: HTMLElement | null }>();
const emit = defineEmits<{ close: []; focusout: [event: FocusEvent] }>();
const drawer = ref<InstanceType<typeof AppDrawer> | null>(null);
const menu = ref<HTMLElement | null>(null);

onMounted(() => {
  // A long press has no trigger to restore, even if a row control previously had focus.
  if (!props.trigger) {
    drawer.value?.forgetReturnFocus();
    return;
  }
  if (!menu.value) return;
  const rect = props.trigger.getBoundingClientRect();
  const height = menu.value.getBoundingClientRect().height;
  menu.value.style.right = `${Math.min(window.innerWidth - 188, Math.max(8, window.innerWidth - rect.right))}px`;
  menu.value.style.top = `${Math.max(4, Math.min(rect.bottom + 4, window.innerHeight - height - 4))}px`;
  menu.value.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
});
</script>

<template>
  <AppDrawer
    v-if="mobile" ref="drawer" open mobile-viewport-edge
    labelledby="realtime-actions-title"
    :initial-focus="trigger ? undefined : '#realtime-actions-title'"
    @close="emit('close')"
  >
    <template #title><h2 id="realtime-actions-title" tabindex="-1">{{ title }}</h2></template>
    <div class="realtime-actions-menu realtime-actions-sheet"><slot /></div>
  </AppDrawer>
  <div
    v-else ref="menu" class="realtime-actions-menu realtime-actions-popover"
    :aria-label="t('realtime.serviceActions')" @click.stop
    @keydown.esc.stop.prevent="emit('close')" @focusout="emit('focusout', $event)"
  >
    <slot />
  </div>
</template>

<style scoped>
.realtime-actions-popover { position: fixed; z-index: 50; display: grid; min-width: 170px; padding: 4px; border: 1px solid var(--line); border-radius: 6px; background: var(--surface-elevated); }
#realtime-actions-title { overflow-wrap: anywhere; outline: none; }
.realtime-actions-sheet { display: grid; padding: 4px 8px max(8px, env(safe-area-inset-bottom)); }
</style>
