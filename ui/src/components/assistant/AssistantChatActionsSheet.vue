<script setup lang="ts">
import type { AssistantChatSummary } from "../../api/types";
import AppDrawer from "../common/AppDrawer.vue";
import AssistantChatActions from "./AssistantChatActions.vue";

defineProps<{
  chat: AssistantChatSummary;
  shareSupported: boolean;
  shareFailed: boolean;
  generatingPostmortem?: boolean;
  postmortemError?: string;
}>();
const emit = defineEmits<{ close: []; rename: []; share: []; generatePostmortem: [] }>();
</script>

<template>
  <Teleport to="body">
    <AppDrawer
      open
      labelledby="assistant-chat-actions-sheet-title"
      panel-class="assistant-chat-actions-sheet"
      mobile-viewport-edge
      @close="emit('close')"
    >
      <template #title>
        <h2 id="assistant-chat-actions-sheet-title" :title="chat.title">{{ chat.title }}</h2>
      </template>
      <AssistantChatActions
        :chat="chat"
        :share-supported="shareSupported"
        :share-failed="shareFailed"
        :generating-postmortem="generatingPostmortem"
        :postmortem-error="postmortemError"
        @rename="emit('rename')"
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
