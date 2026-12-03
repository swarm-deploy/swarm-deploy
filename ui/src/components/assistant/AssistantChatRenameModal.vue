<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";

import type { AssistantChatSummary } from "../../api/types";
import { t } from "../../i18n";
import { useAssistantStore } from "../../stores/assistant";
import AppButton from "../common/AppButton.vue";
import AppModal from "../common/AppModal.vue";

const props = defineProps<{ open: boolean; chat: AssistantChatSummary }>();
const emit = defineEmits<{ close: []; renamed: [title: string] }>();

const assistantStore = useAssistantStore();
const input = ref<HTMLInputElement | null>(null);
const title = ref("");
const error = ref("");
const pending = ref(false);
const normalizedTitle = computed(() => title.value.trim());
const titleLength = computed(() => Array.from(normalizedTitle.value).length);
const tooLong = computed(() => titleLength.value > 60);
const canSubmit = computed(() =>
  normalizedTitle.value.length > 0 &&
  !tooLong.value &&
  normalizedTitle.value !== props.chat.title &&
  !pending.value,
);

watch(() => [props.open, props.chat.id] as const, async ([open]) => {
  if (!open) return;
  title.value = props.chat.title;
  error.value = "";
  await nextTick();
  input.value?.focus();
  input.value?.select();
}, { immediate: true });

function close(): void {
  if (!pending.value) emit("close");
}

async function submit(): Promise<void> {
  if (!canSubmit.value) return;
  pending.value = true;
  error.value = "";
  try {
    const savedTitle = await assistantStore.renameChat(props.chat.id, normalizedTitle.value);
    emit("renamed", savedTitle);
    emit("close");
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : t("assistant.renameChatFailed");
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <Teleport to="body">
    <AppModal
      :open="open"
      labelledby="assistant-chat-rename-title"
      card-class="assistant-chat-rename-card"
      as="form"
      :busy="pending"
      :close-disabled="pending"
      initial-focus=".assistant-chat-rename-input"
      @submit.prevent="submit"
      @close="close"
    >
      <template #title><h2 id="assistant-chat-rename-title">{{ t('assistant.renameChat') }}</h2></template>
      <div class="modal-body assistant-chat-rename-body">
        <label for="assistant-chat-rename-input">{{ t('assistant.renameChatTitle') }}</label>
        <input
          id="assistant-chat-rename-input"
          ref="input"
          v-model="title"
          class="assistant-chat-rename-input"
          type="text"
          autocomplete="off"
          :aria-invalid="tooLong || Boolean(error)"
          :aria-describedby="tooLong || error ? 'assistant-chat-rename-error' : undefined"
          :disabled="pending"
          @input="error = ''"
        />
        <p v-if="tooLong || error" id="assistant-chat-rename-error" class="assistant-chat-rename-error" role="alert">
          {{ tooLong ? t('assistant.titleTooLong') : error }}
        </p>
        <div class="assistant-chat-rename-actions">
          <AppButton variant="secondary" type="button" :disabled="pending" @click="close">
            {{ t('common.cancel') }}
          </AppButton>
          <AppButton type="submit" :disabled="!canSubmit">{{ t('common.save') }}</AppButton>
        </div>
      </div>
    </AppModal>
  </Teleport>
</template>

<style scoped>
:deep(.assistant-chat-rename-card) {
  width: min(460px, 94vw);
}

.assistant-chat-rename-body {
  gap: 8px;
}

.assistant-chat-rename-body label {
  color: var(--muted);
  font-size: 0.82rem;
  font-weight: 600;
}

.assistant-chat-rename-input {
  width: 100%;
  border: 1px solid var(--border-default);
  border-radius: 7px;
  background: var(--surface-input);
  color: var(--text);
  padding: 10px 11px;
  font: inherit;
}

.assistant-chat-rename-input:focus-visible {
  border-color: var(--accent-border);
  outline: 2px solid var(--accent-focus);
  outline-offset: 1px;
}

.assistant-chat-rename-error {
  margin: 0;
  color: var(--error);
  font-size: 0.8rem;
  overflow-wrap: anywhere;
}

.assistant-chat-rename-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 8px;
}
</style>
