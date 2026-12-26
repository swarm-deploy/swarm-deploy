<script setup lang="ts">
import { t } from "../../i18n";

defineOptions({ inheritAttrs: false });
defineProps<{ floating?: boolean; dismissible?: boolean }>();
defineEmits<{ close: [] }>();
</script>

<template>
  <Teleport to="body" :disabled="!floating">
    <div v-bind="$attrs" class="app-notice" :class="{ 'app-notice--floating': floating }">
      <slot />
      <button v-if="dismissible" type="button" class="app-notice-link" @click="$emit('close')">
        {{ t('common.close') }}
      </button>
    </div>
  </Teleport>
</template>

<style scoped>
.app-notice {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--surface-card-soft);
  overflow-wrap: anywhere;
}

.app-notice--floating {
  position: fixed;
  inset-inline-end: 16px;
  inset-block-end: calc(var(--mobile-navigation-height) + 16px);
  z-index: 36;
  max-width: min(460px, calc(100vw - 32px));
  box-shadow: var(--shadow-popover);
}

.app-notice-link,
:slotted(.app-notice-link) {
  border: 0;
  padding: 2px 0;
  background: transparent;
  color: var(--accent-strong);
  font: inherit;
  text-decoration: underline;
  cursor: pointer;
}

.app-notice-link:focus-visible,
:slotted(.app-notice-link:focus-visible) {
  outline: 2px solid var(--accent-focus);
  outline-offset: 2px;
}

.app-notice[role="alert"] > :slotted(strong) {
  color: var(--error);
}
</style>
