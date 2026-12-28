<script setup lang="ts">
import { ref } from "vue";

import { t } from "../../i18n";
import type { AssistantChatSummary } from "../../api/types";
import { AppDrawer } from "@swarm-deploy/uikit/source";
import AssistantChatActions from "./AssistantChatActions.vue";
import AssistantChatTitleEditor from "./AssistantChatTitleEditor.vue";

defineProps<{
  chat: AssistantChatSummary;
  openedByHold: boolean;
  shareSupported: boolean;
  shareFailed: boolean;
  generatingPostmortem?: boolean;
  postmortemError?: string;
}>();
const emit = defineEmits<{
  close: [];
  share: [];
  generatePostmortem: [];
  editingChange: [editing: boolean];
}>();

const titleEditor = ref<InstanceType<typeof AssistantChatTitleEditor> | null>(null);
const editingTitle = ref(false);
const renamePending = ref(false);

function handleEscape(event: KeyboardEvent): void {
  if (!editingTitle.value) return;
  event.preventDefault();
  titleEditor.value?.cancelEditing();
}

function setEditingTitle(editing: boolean): void {
  editingTitle.value = editing;
  emit("editingChange", editing);
}

function cancelTitleEditing(): void {
  titleEditor.value?.cancelEditing();
}

defineExpose({ cancelTitleEditing });
</script>

<template>
  <Teleport to="body">
    <AppDrawer
      :close-label="t('common.closeModal')"
      open
      labelledby="assistant-chat-actions-sheet-title"
      panel-class="assistant-chat-actions-sheet"
      mobile-viewport-edge
      :opened-by-hold="openedByHold"
      :show-close="false"
      :close-disabled="renamePending"
      @escape="handleEscape"
      @close="emit('close')"
    >
      <template #title>
        <AssistantChatTitleEditor
          ref="titleEditor"
          :chat="chat"
          title-id="assistant-chat-actions-sheet-title"
          @editing-change="setEditingTitle"
          @pending-change="renamePending = $event"
        />
      </template>
      <AssistantChatActions
        :chat="chat"
        :share-supported="shareSupported"
        :share-failed="shareFailed"
        :generating-postmortem="generatingPostmortem"
        :postmortem-error="postmortemError"
        @share="emit('share')"
        @generate-postmortem="emit('generatePostmortem')"
      />
    </AppDrawer>
  </Teleport>
</template>

<style scoped>
:deep(.assistant-chat-actions-sheet) {
  width: min(400px, 100vw);
}

:deep(.assistant-chat-actions-sheet .app-drawer-body) {
  padding: 4px 18px max(18px, env(safe-area-inset-bottom));
}

@media (max-width: 650px) {
  :deep(.assistant-chat-actions-sheet) {
    width: 100vw;
    max-height: calc(100dvh - max(16px, env(safe-area-inset-top)));
    border-bottom: 0;
  }
}
</style>
