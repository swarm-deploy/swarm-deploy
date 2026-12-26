<script setup lang="ts">
import { computed } from "vue";

import type { AssistantMessageContext } from "../../api/types";
import { t } from "../../i18n";
import DeploymentIcon from "../overview/DeploymentIcon.vue";

const props = defineProps<{ reference: AssistantMessageContext; removable?: boolean }>();
const emit = defineEmits<{ remove: [] }>();

const icons = {
  stack: "stack", service: "service", deployment: "running", commit: "commit", alert: "warning", node: "node",
  task: "service", secret: "secret", network: "network", page: "config",
} as const;

const label = computed(() => {
  const ref = props.reference;
  switch (ref.type) {
    case "stack": return ref.params.stack;
    case "service": return `${ref.params.stack} / ${ref.params.service}`;
    case "deployment": return t("assistant.context.deployment", {
      id: ref.params.attempt_id ? `${ref.params.deployment_id} / ${ref.params.attempt_id}` : ref.params.deployment_id,
    });
    case "commit": return t("assistant.context.commit", { id: ref.params.commit });
    case "alert": return t("assistant.context.alert", { id: ref.params.alert_id });
    case "node": return t("assistant.context.node", { id: ref.params.node_id });
    case "task": return t("assistant.context.task", { id: ref.params.task_id });
    case "secret": return ref.params.secret_name;
    case "network": return ref.params.network_name;
    case "page": return t(`assistant.context.${ref.params.page}`);
  }
});
</script>

<template>
  <span class="assistant-context-chip" :title="label">
    <DeploymentIcon :name="icons[reference.type]" />
    <span class="assistant-context-label">{{ label }}</span>
    <button v-if="removable" type="button" class="assistant-context-remove"
      :aria-label="t('assistant.context.remove', { label })" @click="emit('remove')">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" aria-hidden="true">
        <path d="m7 7 10 10M17 7 7 17" />
      </svg>
    </button>
  </span>
</template>

<style scoped>
.assistant-context-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  max-width: 100%;
  padding: 2px 6px;
  border: 1px solid var(--border-default);
  border-radius: 6px;
  background: var(--surface-control-strong);
  color: var(--text);
  font-size: 0.75rem;
  line-height: 1.4;
}

.assistant-context-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.assistant-context-remove {
  display: grid;
  place-items: center;
  flex: 0 0 auto;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--muted);
}

.assistant-context-remove:hover {
  background: var(--surface-muted-strong);
  color: var(--text);
}

.assistant-context-remove:focus-visible {
  outline: 1px solid var(--accent-focus);
}

.assistant-context-remove svg {
  width: 16px;
  height: 16px;
}
</style>
