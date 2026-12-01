<script setup lang="ts">
import { formatNumber, t } from "../../i18n";
import type { AssistantChatSummary } from "../../api/types";

defineProps<{ chat: AssistantChatSummary }>();
const emit = defineEmits<{ rename: [] }>();

function formatTokens(value: number | undefined): string {
  return value === undefined ? "—" : formatNumber(value);
}
</script>

<template>
  <div class="assistant-chat-actions-content">
    <dl class="assistant-chat-actions-usage">
      <div>
        <dt>{{ t('assistant.totalTokens') }}</dt>
        <dd>{{ formatTokens(chat.token_usage?.total_tokens) }}</dd>
      </div>
      <div>
        <dt>{{ t('assistant.chatUsageInput') }}</dt>
        <dd>{{ formatTokens(chat.token_usage?.input_tokens) }}</dd>
      </div>
      <div>
        <dt>{{ t('assistant.chatUsageOutput') }}</dt>
        <dd>{{ formatTokens(chat.token_usage?.output_tokens) }}</dd>
      </div>
    </dl>
    <div class="assistant-chat-actions-divider" />
    <button type="button" class="assistant-chat-actions-rename" @click="emit('rename')">
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path d="m4 20 4.25-1 10.5-10.5a2.12 2.12 0 0 0-3-3L5.25 16 4 20Z" />
        <path d="m14.5 6.75 2.75 2.75" />
      </svg>
      <span>{{ t('assistant.rename') }}</span>
    </button>
  </div>
</template>

<style scoped>
.assistant-chat-actions-content {
  min-width: 0;
}

.assistant-chat-actions-usage {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin: 0;
}

.assistant-chat-actions-usage > div {
  min-width: 0;
  display: grid;
  gap: 4px;
}

.assistant-chat-actions-usage dt {
  color: var(--muted);
  font-size: 0.75rem;
  line-height: 1.2;
}

.assistant-chat-actions-usage dd {
  margin: 0;
  overflow: hidden;
  color: var(--text);
  font-size: 0.9rem;
  font-variant-numeric: tabular-nums;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.assistant-chat-actions-usage > div:first-child dd {
  font-weight: 750;
}

.assistant-chat-actions-divider {
  height: 1px;
  margin: 14px 0 8px;
  background: var(--line);
}

.assistant-chat-actions-rename {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 10px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text);
  padding: 9px 8px;
  font: inherit;
  text-align: left;
}

.assistant-chat-actions-rename:hover {
  background: var(--surface-hover-strong);
  transform: none;
  filter: none;
}

.assistant-chat-actions-rename:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 1px;
}

.assistant-chat-actions-rename svg {
  width: 18px;
  height: 18px;
  flex: 0 0 18px;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.7;
  stroke-linecap: round;
  stroke-linejoin: round;
}
</style>
