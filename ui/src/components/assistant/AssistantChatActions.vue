<script setup lang="ts">
import { formatNumber, t } from "../../i18n";
import { assistantChatMarkdownURL } from "../../api/assistant";
import type { AssistantChatSummary } from "../../api/types";

defineProps<{
  chat: AssistantChatSummary;
  shareSupported: boolean;
  shareFailed: boolean;
  generatingPostmortem?: boolean;
  postmortemError?: string;
}>();
const emit = defineEmits<{ share: []; generatePostmortem: [] }>();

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
    <button
      v-if="chat.incident_investigation"
      type="button"
      class="assistant-chat-actions-action assistant-chat-actions-postmortem"
      :disabled="generatingPostmortem"
      :aria-busy="generatingPostmortem"
      @click="emit('generatePostmortem')"
    >
      <span v-if="generatingPostmortem" class="assistant-chat-actions-spinner" aria-hidden="true" />
      <svg v-else viewBox="0 0 24 24" aria-hidden="true">
        <path d="M7 3h7l4 4v14H7z" />
        <path d="M14 3v5h5M10 12h5M10 16h5" />
      </svg>
      <span>{{ generatingPostmortem ? t('assistant.generatingPostmortem') : t('assistant.generatePostmortem') }}</span>
    </button>
    <p v-if="postmortemError" class="assistant-chat-actions-error" role="alert">
      {{ postmortemError }}
    </p>
    <button
      v-if="shareSupported"
      type="button"
      class="assistant-chat-actions-action assistant-chat-actions-share"
      @click="emit('share')"
    >
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <circle cx="18" cy="5" r="3" />
        <circle cx="6" cy="12" r="3" />
        <circle cx="18" cy="19" r="3" />
        <path d="m8.6 10.5 6.8-4m-6.8 7 6.8 4" />
      </svg>
      <span>{{ t('assistant.share') }}</span>
    </button>
    <p v-if="shareFailed" class="assistant-chat-actions-error" role="alert">
      {{ t('assistant.shareChatFailed') }}
    </p>
    <a
      class="assistant-chat-actions-action"
      :href="assistantChatMarkdownURL(chat.id)"
      download
    >
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path d="M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5" />
      </svg>
      <span>{{ t('assistant.downloadChatMarkdown') }}</span>
    </a>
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

.assistant-chat-actions-action {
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
  text-decoration: none;
}

.assistant-chat-actions-action:hover {
  background: var(--surface-hover-strong);
  transform: none;
  filter: none;
}

.assistant-chat-actions-action:disabled {
  cursor: wait;
  opacity: 0.65;
}

.assistant-chat-actions-action:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 1px;
}

.assistant-chat-actions-action svg {
  width: 18px;
  height: 18px;
  flex: 0 0 18px;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.7;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.assistant-chat-actions-error {
  margin: 2px 8px 6px 36px;
  color: var(--error);
  font-size: 0.75rem;
  line-height: 1.35;
}

.assistant-chat-actions-spinner {
  width: 16px;
  height: 16px;
  flex: 0 0 16px;
  border: 2px solid color-mix(in srgb, currentColor 28%, transparent);
  border-top-color: currentColor;
  border-radius: 50%;
  animation: assistant-chat-actions-spin 700ms linear infinite;
}

@keyframes assistant-chat-actions-spin {
  to { transform: rotate(360deg); }
}
</style>
