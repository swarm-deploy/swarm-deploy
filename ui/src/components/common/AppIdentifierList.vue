<script setup lang="ts">
import { t } from "../../i18n";
import AppCopyButton from "./AppCopyButton.vue";

defineProps<{
  identifiers: { key: string; label: string; value: string }[];
}>();
</script>

<template>
  <dl class="app-identifier-list">
    <div v-for="identifier in identifiers" :key="identifier.key">
      <dt>{{ identifier.label }}</dt>
      <dd>
        <code v-if="identifier.value" :title="identifier.value">{{ identifier.value }}</code>
        <span v-else class="app-identifier-missing">—</span>
      </dd>
      <AppCopyButton
        v-if="identifier.value"
        :value="identifier.value"
        color="var(--muted)"
        :label="t('common.copyIdentifier', { identifier: identifier.label.toLowerCase() })"
        :title="t('common.copyIdentifier', { identifier: identifier.label })"
        :copied-label="t('common.identifierCopied', { identifier: identifier.label })"
      />
    </div>
  </dl>
</template>

<style scoped>
.app-identifier-list { margin: 0; }
.app-identifier-list > div { min-width: 0; display: grid; grid-template-columns: 80px minmax(0, 1fr) 28px; align-items: center; gap: 8px; min-height: 36px; border-bottom: 1px solid var(--border-subtle); }
.app-identifier-list > div:last-child { border-bottom: 0; }
.app-identifier-list dt { color: var(--muted); font-size: .68rem; }
.app-identifier-list dd { min-width: 0; margin: 0; }
.app-identifier-list code { display: block; min-width: 0; overflow: hidden; color: var(--text); font-size: .7rem; text-overflow: ellipsis; white-space: nowrap; }
.app-identifier-missing { color: var(--muted); font-size: .78rem; }
</style>
