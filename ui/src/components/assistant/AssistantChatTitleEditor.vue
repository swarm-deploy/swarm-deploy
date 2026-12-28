<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";

import type { AssistantChatSummary } from "../../api/types";
import { t } from "../../i18n";
import { useAssistantStore } from "../../stores/assistant";

const props = defineProps<{
  chat: AssistantChatSummary;
  titleId: string;
}>();
const emit = defineEmits<{
  editingChange: [editing: boolean];
  pendingChange: [pending: boolean];
}>();

const assistantStore = useAssistantStore();
const input = ref<HTMLInputElement | null>(null);
const editing = ref(false);
const title = ref("");
const error = ref("");
const pending = ref(false);
const normalizedTitle = computed(() => title.value.trim());
const titleLength = computed(() => Array.from(normalizedTitle.value).length);
const tooLong = computed(() => titleLength.value > 60);
const canSave = computed(() => normalizedTitle.value.length > 0 && !tooLong.value && !pending.value);
const errorId = computed(() => `${props.titleId}-rename-error`);

watch(() => props.chat.id, () => {
  editing.value = false;
  title.value = props.chat.title;
  error.value = "";
  pending.value = false;
});

async function startEditing(): Promise<void> {
  title.value = props.chat.title;
  error.value = "";
  editing.value = true;
  emit("editingChange", true);
  await nextTick();
  input.value?.focus();
  input.value?.select();
}

function cancelEditing(): void {
  if (!editing.value || pending.value) return;
  title.value = props.chat.title;
  error.value = "";
  editing.value = false;
  emit("editingChange", false);
}

async function save(): Promise<void> {
  if (!canSave.value) return;
  if (normalizedTitle.value === props.chat.title) {
    cancelEditing();
    return;
  }

  pending.value = true;
  error.value = "";
  emit("pendingChange", true);
  try {
    title.value = await assistantStore.renameChat(props.chat.id, normalizedTitle.value);
    editing.value = false;
    emit("editingChange", false);
  } catch (reason) {
    error.value = reason instanceof Error && reason.message
      ? reason.message
      : t("assistant.renameChatFailed");
  } finally {
    pending.value = false;
    emit("pendingChange", false);
  }
}

function clearError(): void {
  error.value = "";
}

defineExpose({ cancelEditing });
</script>

<template>
  <div class="assistant-chat-title-editor">
    <div class="assistant-chat-title-editor-row">
      <h2 v-if="!editing" tabindex="-1" :id="titleId" :title="chat.title">{{ chat.title }}</h2>
      <input
        v-else
        :id="titleId"
        ref="input"
        v-model="title"
        class="assistant-chat-title-input"
        type="text"
        autocomplete="off"
        :aria-label="t('assistant.renameChatTitle')"
        :aria-invalid="tooLong || Boolean(error)"
        :aria-describedby="tooLong || error ? errorId : undefined"
        :disabled="pending"
        @input="clearError"
        @keydown.enter.prevent.stop="save"
      />
      <button
        v-if="!editing"
        type="button"
        class="assistant-chat-title-action"
        :aria-label="t('assistant.editChatTitle')"
        :title="t('assistant.editChatTitle')"
        @click="startEditing"
      >
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="m4 20 4.25-1 10.5-10.5a2.12 2.12 0 0 0-3-3L5.25 16 4 20Z" />
          <path d="m14.5 6.75 2.75 2.75" />
        </svg>
      </button>
      <button
        v-else
        type="button"
        class="assistant-chat-title-action"
        :aria-label="t('assistant.saveChatTitle')"
        :title="t('assistant.saveChatTitle')"
        :disabled="!canSave"
        @click="save"
      >
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="m5 12.5 4.25 4.25L19 7" />
        </svg>
      </button>
    </div>
    <p v-if="tooLong || error" :id="errorId" class="assistant-chat-title-error" role="alert">
      {{ tooLong ? t('assistant.titleTooLong') : error }}
    </p>
  </div>
</template>

<style scoped>
.assistant-chat-title-editor {
  min-width: 0;
}

.assistant-chat-title-editor-row {
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}

.assistant-chat-title-editor h2 {
  outline: none;
  min-width: 0;
  flex: 1 1 auto;
  margin: 0;
  overflow: hidden;
  color: var(--text);
  font-size: 0.92rem;
  font-weight: 650;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.assistant-chat-title-input {
  min-width: 0;
  width: 100%;
  flex: 1 1 auto;
  border: 1px solid var(--border-default);
  border-radius: 6px;
  background: var(--surface-input);
  color: var(--text);
  padding: 7px 8px;
  font: inherit;
  line-height: 1.2;
}

.assistant-chat-title-input:focus-visible {
  border-color: var(--accent-border);
  outline: 1px solid var(--accent-border);
  outline-offset: 1px;
  box-shadow: none;
}

.assistant-chat-title-action {
  width: 32px;
  height: 32px;
  display: grid;
  flex: 0 0 auto;
  place-items: center;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted);
  padding: 0;
  transform: none;
  filter: none;
}

.assistant-chat-title-action:hover:not(:disabled) {
  background: var(--surface-hover-strong);
  color: var(--text);
  transform: none;
  filter: none;
}

.assistant-chat-title-action:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 1px;
}

.assistant-chat-title-action:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.assistant-chat-title-action svg {
  width: 19px;
  height: 19px;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.7;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.assistant-chat-title-error {
  margin: 5px 40px 0 0;
  color: var(--error);
  font-size: 0.75rem;
  line-height: 1.35;
  overflow-wrap: anywhere;
}
</style>
