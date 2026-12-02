<script setup lang="ts">
import { listAssistantArtifacts } from "../../api/assistant";
import type { AssistantArtifactCatalogItem } from "../../api/types";
import { t } from "../../i18n";
import { formatDate } from "../../utils/format";
import AppCopyButton from "../common/AppCopyButton.vue";
import AppPagination from "../common/AppPagination.vue";

const emit = defineEmits<{
  openArtifact: [artifactID: string];
  openChat: [chatID: string];
}>();

const pageQuery = { limit: 20 };

async function loadPage(query: typeof pageQuery, cursor?: string) {
  const response = await listAssistantArtifacts({ ...query, cursor });
  if (!Array.isArray(response?.artifacts)) throw new Error(t("assistant.invalidArtifactsResponse"));
  return { items: response.artifacts, nextCursor: response.next_cursor };
}

function artifactGroup(type: string): "postmortems" | "pullRequests" | "gitBranches" | "other" {
  if (type === "postmortem") return "postmortems";
  if (type === "pull_request") return "pullRequests";
  if (type === "git_branch") return "gitBranches";
  return "other";
}

function groupedArtifacts(items: AssistantArtifactCatalogItem[]) {
  const groups = [
    { key: "postmortems", label: t("assistant.artifactGroupPostmortems"), items: [] as AssistantArtifactCatalogItem[] },
    { key: "pullRequests", label: t("assistant.artifactGroupPullRequests"), items: [] as AssistantArtifactCatalogItem[] },
    { key: "gitBranches", label: t("assistant.artifactGroupGitBranches"), items: [] as AssistantArtifactCatalogItem[] },
    { key: "other", label: t("assistant.artifactGroupOther"), items: [] as AssistantArtifactCatalogItem[] },
  ];
  for (const artifact of items) {
    groups.find((group) => group.key === artifactGroup(artifact.type))?.items.push(artifact);
  }
  return groups.filter((group) => group.items.length > 0);
}

function artifactTypeLabel(type: string): string {
  if (type === "postmortem") return t("assistant.artifactPostmortem");
  if (type === "pull_request") return t("assistant.artifactPullRequest");
  if (type === "git_branch") return t("assistant.artifactBranch");
  return t("assistant.artifactUnknownType", { type });
}

function artifactTimestamp(artifact: AssistantArtifactCatalogItem): string | undefined {
  return artifact.occurred_at || artifact.created_at || artifact.updated_at;
}
</script>

<template>
  <div class="assistant-artifact-list">
    <AppPagination
      class="assistant-artifact-pagination"
      :label="t('assistant.artifactPagination')"
      :query="pageQuery"
      :load-page="loadPage"
      hide-when-empty
      v-slot="{ items, loading, error, retry }"
    >
      <div class="assistant-artifact-catalog" :aria-busy="loading">
      <p v-if="loading" class="assistant-artifact-state" role="status">{{ t('assistant.loadingArtifacts') }}</p>
      <div v-else-if="error" class="assistant-artifact-state assistant-artifact-state-error" role="alert">
        <p>{{ t('assistant.loadArtifactsFailed', { error }) }}</p>
        <button type="button" @click="retry">{{ t('common.retry') }}</button>
      </div>
      <p v-else-if="items.length === 0" class="assistant-artifact-state">{{ t('assistant.noArtifacts') }}</p>
      <div v-else class="assistant-artifact-groups">
        <section
          v-for="group in groupedArtifacts(items)"
          :key="group.key"
          class="assistant-artifact-group"
        >
          <h3>{{ group.label }}</h3>
          <div class="assistant-artifact-rows">
            <article
              v-for="artifact in group.items"
              :key="artifact.id"
              class="assistant-artifact-row"
            >
              <span class="assistant-artifact-row-icon" :class="`type-${artifact.type}`" aria-hidden="true">
                <svg v-if="artifact.type === 'postmortem'" viewBox="0 0 24 24">
                  <path d="M7 3h7l4 4v14H7z" />
                  <path d="M14 3v5h5M10 12h5M10 16h5" />
                </svg>
                <svg v-else-if="artifact.type === 'pull_request'" viewBox="0 0 24 24">
                  <circle cx="6" cy="5" r="2" /><circle cx="18" cy="19" r="2" />
                  <path d="M6 7v12M18 17V9a4 4 0 0 0-4-4h-2M14 2l-3 3 3 3" />
                </svg>
                <svg v-else-if="artifact.type === 'git_branch'" viewBox="0 0 24 24">
                  <circle cx="6" cy="5" r="2" /><circle cx="18" cy="7" r="2" /><circle cx="6" cy="19" r="2" />
                  <path d="M6 7v10M8 13h3a7 7 0 0 0 7-4" />
                </svg>
                <svg v-else viewBox="0 0 24 24">
                  <path d="M7 3h7l4 4v14H7zM14 3v5h5" />
                </svg>
              </span>

              <div class="assistant-artifact-row-content">
                <div class="assistant-artifact-row-heading">
                  <button
                    v-if="artifact.type === 'postmortem' && artifact.id"
                    type="button"
                    class="assistant-artifact-row-label"
                    :data-assistant-artifact-id="artifact.id"
                    :aria-label="t('assistant.openArtifact', { label: artifact.label })"
                    @click="emit('openArtifact', artifact.id)"
                  >
                    {{ artifact.label }}
                  </button>
                  <a
                    v-else-if="artifact.url"
                    class="assistant-artifact-row-label"
                    :href="artifact.url"
                    target="_blank"
                    rel="noopener noreferrer"
                    :aria-label="t('assistant.openArtifact', { label: artifact.label })"
                  >
                    <span>{{ artifact.label }}</span>
                    <svg class="assistant-artifact-external" viewBox="0 0 24 24" aria-hidden="true">
                      <path d="M14 5h5v5M19 5l-9 9M19 13v5a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1h5" />
                    </svg>
                  </a>
                  <span v-else class="assistant-artifact-row-label assistant-artifact-row-label-static">
                    {{ artifact.label }}
                  </span>
                  <AppCopyButton
                    v-if="artifact.type === 'git_branch' && !artifact.url"
                    :value="artifact.label"
                    :label="t('assistant.copyBranch')"
                    :copied-label="t('assistant.branchCopied')"
                    color="var(--muted)"
                  />
                </div>
                <p v-if="artifact.summary" class="assistant-artifact-row-summary">{{ artifact.summary }}</p>
                <div class="assistant-artifact-row-meta">
                  <span>{{ artifactTypeLabel(artifact.type) }}</span>
                  <time v-if="artifactTimestamp(artifact)" :datetime="artifactTimestamp(artifact)">
                    {{ formatDate(artifactTimestamp(artifact), { dateStyle: 'medium', timeStyle: 'short' }) }}
                  </time>
                  <button type="button" @click="emit('openChat', artifact.source_chat_id)">
                    {{ artifact.source_chat_title }}
                  </button>
                </div>
              </div>
            </article>
          </div>
        </section>
      </div>
      </div>
    </AppPagination>
  </div>
</template>

<style scoped>
.assistant-artifact-list {
  min-width: 0;
  min-height: 0;
  overflow: auto;
}

.assistant-artifact-catalog {
  min-width: 0;
  padding: 12px 16px 18px;
}

.assistant-artifact-state {
  margin: 24px 0;
  color: var(--muted);
  text-align: center;
}

.assistant-artifact-state-error p {
  margin: 0 0 10px;
  color: var(--error);
}

.assistant-artifact-state-error button,
.assistant-artifact-row-meta button,
.assistant-artifact-row-label {
  border: 0;
  background: transparent;
  color: var(--interactive-primary);
  font: inherit;
}

.assistant-artifact-state-error button {
  border: 1px solid var(--border-default);
  border-radius: 6px;
  padding: 7px 12px;
}

.assistant-artifact-groups,
.assistant-artifact-group {
  min-width: 0;
}

.assistant-artifact-group + .assistant-artifact-group {
  margin-top: 18px;
}

.assistant-artifact-group h3 {
  margin: 0 0 5px;
  color: var(--muted);
  font-size: 0.74rem;
  font-weight: 650;
  letter-spacing: 0.02em;
  text-transform: uppercase;
}

.assistant-artifact-rows {
  border-block: 1px solid var(--border-default);
}

.assistant-artifact-row {
  min-width: 0;
  display: grid;
  grid-template-columns: 28px minmax(0, 1fr);
  gap: 9px;
  padding: 10px 2px;
}

.assistant-artifact-row + .assistant-artifact-row {
  border-top: 1px solid var(--border-default);
}

.assistant-artifact-row-icon {
  width: 28px;
  height: 28px;
  display: grid;
  place-items: center;
  border-radius: 6px;
  background: var(--accent-muted);
  color: var(--accent-strong);
}

.assistant-artifact-row-icon svg,
.assistant-artifact-external {
  fill: none;
  stroke: currentColor;
  stroke-linecap: round;
  stroke-linejoin: round;
  stroke-width: 1.7;
}

.assistant-artifact-row-icon svg {
  width: 15px;
  height: 15px;
}

.assistant-artifact-row-content,
.assistant-artifact-row-heading {
  min-width: 0;
}

.assistant-artifact-row-heading {
  display: flex;
  align-items: center;
  gap: 4px;
}

.assistant-artifact-row-label {
  min-width: 0;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  overflow: hidden;
  padding: 0;
  font-size: 0.86rem;
  font-weight: 650;
  line-height: 1.25;
  text-align: left;
  text-decoration: none;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.assistant-artifact-row-label > span {
  overflow: hidden;
  text-overflow: ellipsis;
}

.assistant-artifact-row-label-static {
  color: var(--text);
}

.assistant-artifact-row-label:hover:not(.assistant-artifact-row-label-static) {
  text-decoration: underline;
}

.assistant-artifact-row-label:focus-visible,
.assistant-artifact-row-meta button:focus-visible,
.assistant-artifact-state-error button:focus-visible {
  border-radius: 4px;
  outline: 2px solid var(--accent-focus);
  outline-offset: 2px;
}

.assistant-artifact-external {
  width: 13px;
  height: 13px;
  flex: 0 0 13px;
}

.assistant-artifact-row-summary {
  margin: 3px 0 0;
  overflow-wrap: anywhere;
  color: var(--text-secondary, var(--muted));
  font-size: 0.78rem;
  line-height: 1.35;
}

.assistant-artifact-row-meta {
  min-width: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 3px 8px;
  margin-top: 5px;
  color: var(--muted);
  font-size: 0.7rem;
  line-height: 1.25;
}

.assistant-artifact-row-meta button {
  min-width: 0;
  overflow: hidden;
  padding: 0;
  text-align: left;
  text-overflow: ellipsis;
  white-space: nowrap;
}

:deep(.assistant-artifact-pagination) {
  justify-content: space-between;
  margin: 0;
  padding: 0 16px 16px;
}

@media (max-width: 640px) {
  .assistant-artifact-catalog {
    padding-inline: 12px;
  }

  :deep(.assistant-artifact-pagination) {
    padding-inline: 12px;
  }
}
</style>
