<script setup lang="ts">
import { resolveComponent } from "vue";
import { AppButton as KitButton } from "@swarm-deploy/uikit/source";
import type { RouteLocationRaw } from "vue-router";

withDefaults(
  defineProps<{
    type?: "button" | "submit" | "reset";
    variant?: "primary" | "secondary" | "danger";
    compact?: boolean;
    to?: RouteLocationRaw;
  }>(),
  {
    type: "button",
    variant: "primary",
    compact: false,
  },
);
</script>

<template>
  <KitButton
    v-bind="to ? { as: resolveComponent('RouterLink'), to } : { type }"
    :variant="variant"
    :compact="compact"
    class="app-button"
    :class="`app-button--${variant}`"
  >
    <slot />
  </KitButton>
</template>

<style scoped>
.app-button {
  white-space: normal;
  overflow-wrap: anywhere;
}
</style>
