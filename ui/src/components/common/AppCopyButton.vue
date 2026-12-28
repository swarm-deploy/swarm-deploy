<script setup lang="ts">
import { AppCopyButton as KitCopyButton } from "@swarm-deploy/uikit/source";
import { t } from "../../i18n";

defineProps<{ value: string | null; label: string; copiedLabel?: string }>();
</script>

<template>
  <KitCopyButton
    :value="value"
    :label="label"
    :copied-label="copiedLabel ?? t('common.copied')"
    :copied-title="t('common.copied')"
  >
    <slot />
  </KitCopyButton>
</template>
