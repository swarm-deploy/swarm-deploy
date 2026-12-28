<script setup lang="ts">
import { t } from "../../i18n";
import { computed, ref } from "vue";

import { useRouter } from "vue-router";
import { AppModal, AppTable } from "@swarm-deploy/uikit/source";
import { useAssistantStore } from "../../stores/assistant";
import { useOverviewStore } from "../../stores/overview";
import { openNewAssistantChat } from "../../router/assistant";
import { formatDate, shortCommitHash } from "../../utils/format";

const router = useRouter();
const overviewStore = useOverviewStore();
const assistantStore = useAssistantStore();
const modal = ref<InstanceType<typeof AppModal> | null>(null);

const commitDetails = computed(() => overviewStore.commitDetailsData);
const currentCommitHash = computed(() => commitDetails.value?.full_hash || overviewStore.commitDetailsHash);
const shortHash = computed(() => {
  return shortCommitHash(currentCommitHash.value);
});
const titleText = computed(() => {
  const author = commitDetails.value?.author || t("commit.unknownAuthor");
  if (!currentCommitHash.value.trim()) {
    return t("commit.details");
  }

  return t("commit.byAuthor", { commit: shortHash.value, author });
});
const changedFilesText = computed(() => {
  const files = Array.isArray(commitDetails.value?.changed_files) ? commitDetails.value?.changed_files : [];
  if (!files || files.length === 0) {
    return t("common.notApplicable");
  }

  return files.join(", ");
});
const commitMessageText = computed(() => {
  const message = commitDetails.value?.message?.trim();
  if (!message) {
    return t("common.notApplicable");
  }

  return message;
});
const explainDisabled = computed(() => {
  return (
    !assistantStore.enabled ||
    assistantStore.pending ||
    !commitDetails.value ||
    !/^[a-f0-9]{40}$/i.test(currentCommitHash.value.trim()) ||
    overviewStore.commitDetailsLoading ||
    overviewStore.commitDetailsError.length > 0
  );
});

function closeCommitDetailsModal() {
  overviewStore.closeCommitDetailsModal();
}

async function explainWithAI() {
  const commitHash = currentCommitHash.value.trim().toLowerCase();
  if (!commitHash || explainDisabled.value) {
    return;
  }

  modal.value?.forgetReturnFocus();
  if (!await openNewAssistantChat(router, "prepared")) return;
  closeCommitDetailsModal();
  await assistantStore.sendMessage(
    t("assistant.explainCommitPrompt"),
    [{ type: "commit", params: { commit: commitHash } }],
    t("assistant.context.commit", { id: commitHash }),
  );
}
</script>

<template>
  <AppModal
    :close-label="t('common.closeModal')"
    :open="overviewStore.commitDetailsModalOpen"
    labelledby="commit-details-title"
    header-class="commit-details-modal-header"
    ref="modal"
    close-class="commit-header-icon-button"
    @close="closeCommitDetailsModal"
  >
    <template #title>
      <h2 id="commit-details-title">{{ titleText }}</h2>
    </template>
    <template #actions>
      <button
        class="commit-header-icon-button commit-explain-button"
        type="button"
        :aria-label="t('assistant.explainCommit')"
        :title="t('assistant.explainCommit')"
        :disabled="explainDisabled"
        @click="explainWithAI"
      >
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="m12 3 1.15 3.1a4 4 0 0 0 2.35 2.35L18.6 9.6l-3.1 1.15a4 4 0 0 0-2.35 2.35L12 16.2l-1.15-3.1a4 4 0 0 0-2.35-2.35L5.4 9.6l3.1-1.15a4 4 0 0 0 2.35-2.35L12 3Z" />
          <path d="m18.5 15 .55 1.45L20.5 17l-1.45.55L18.5 19l-.55-1.45L16.5 17l1.45-.55L18.5 15Z" />
        </svg>
      </button>
    </template>

    <div class="modal-body">
      <p v-if="overviewStore.commitDetailsLoading" class="meta">{{ t('commit.loading') }}</p>
      <p v-else-if="overviewStore.commitDetailsError" class="meta">
        {{ t('commit.loadError', { error: overviewStore.commitDetailsError }) }}
      </p>
      <AppTable compact v-else summary :label="t('commit.details')">
          <tr>
            <th scope="row">{{ t('commit.hash') }}</th>
            <td>{{ currentCommitHash || t('common.notApplicable') }}</td>
          </tr>
          <tr>
            <th scope="row">{{ t('common.author') }}</th>
            <td>{{ commitDetails?.author || t('common.notApplicable') }}</td>
          </tr>
          <tr>
            <th scope="row">{{ t('common.message') }}</th>
            <td class="commit-details-message">{{ commitMessageText }}</td>
          </tr>
          <tr>
            <th scope="row">{{ t('common.date') }}</th>
            <td>{{ formatDate(commitDetails?.date) }}</td>
          </tr>
          <tr>
            <th scope="row">{{ t('commit.changedFiles') }}</th>
            <td>{{ changedFilesText }}</td>
          </tr>
      </AppTable>
    </div>
  </AppModal>
</template>

<style scoped>
:deep(.commit-details-modal-header) {
  padding-right: 92px;
}

:deep(.commit-header-icon-button) {
  width: 36px;
  height: 36px;
  display: grid;
  place-items: center;
  padding: 0;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--muted);
  transition: background-color 150ms ease, color 150ms ease, opacity 150ms ease;
}

:deep(.commit-header-icon-button) svg {
  width: 20px;
  height: 20px;
}

:deep(.commit-header-icon-button):hover:not(:disabled) {
  background: var(--surface-hover-strong);
  color: var(--text);
  filter: none;
  transform: none;
}

:deep(.commit-header-icon-button):focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 2px;
}

:deep(.commit-header-icon-button):disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

:deep(.commit-header-icon-button):disabled:hover {
  background: transparent;
  filter: none;
  transform: none;
}

.commit-explain-button {
  position: absolute;
  z-index: 2;
  top: 8px;
  right: 52px;
}

@media (max-width: 650px) {
  :deep(.commit-details-modal-header) {
    padding-right: 88px;
  }

  .commit-explain-button {
    top: 6px;
    right: 50px;
  }
}
</style>
