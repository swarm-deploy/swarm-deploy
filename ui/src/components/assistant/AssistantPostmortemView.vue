<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from "vue";

import { getAssistantPostmortem } from "../../api/assistant";
import { ApiError } from "../../api/client";
import type { AssistantPostmortem } from "../../api/types";
import { t } from "../../i18n";
import { renderAssistantMarkdown } from "../../utils/assistantMarkdown";
import { formatDate } from "../../utils/format";
import AppCopyButton from "../common/AppCopyButton.vue";

const props = defineProps<{ artifactId: string }>();
const emit = defineEmits<{ back: []; openChat: [chatID: string] }>();
defineSlots<{ drawerActions(): unknown }>();

const postmortem = ref<AssistantPostmortem>();
const loading = ref(false);
const error = ref("");
const notFound = ref(false);
let requestID = 0;
let controller: AbortController | undefined;

async function load(): Promise<void> {
  const current = ++requestID;
  controller?.abort();
  controller = new AbortController();
  loading.value = true;
  error.value = "";
  notFound.value = false;
  postmortem.value = undefined;
  try {
    const result = await getAssistantPostmortem(props.artifactId, controller.signal);
    if (current === requestID) postmortem.value = result;
  } catch (reason) {
    if (controller.signal.aborted || current !== requestID) return;
    if (reason instanceof ApiError && reason.status === 404) {
      notFound.value = true;
    } else {
      error.value = reason instanceof Error && reason.message ? reason.message : t("common.requestFailed");
    }
  } finally {
    if (current === requestID) loading.value = false;
  }
}

watch(() => props.artifactId, () => { void load(); }, { immediate: true });
onBeforeUnmount(() => {
  requestID++;
  controller?.abort();
});

function resourceLabel(stack: string, service: string): string {
  return service ? `${stack}/${service}` : stack;
}
</script>

<template>
  <div class="assistant-postmortem" :aria-busy="loading">
    <header class="assistant-postmortem-header">
      <button
        type="button"
        class="assistant-postmortem-back"
        :aria-label="t('assistant.backFromArtifact')"
        :title="t('assistant.backFromArtifact')"
        @click="emit('back')"
      >
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 18-6-6 6-6" /></svg>
      </button>
      <div class="assistant-postmortem-heading">
        <span>{{ t('assistant.artifactPostmortem') }}</span>
        <h2 :title="postmortem?.title">{{ postmortem?.title || t('assistant.postmortem') }}</h2>
      </div>
      <AppCopyButton
        v-if="postmortem"
        :value="postmortem.markdown"
        :label="t('assistant.copyPostmortemMarkdown')"
        :copied-label="t('assistant.postmortemMarkdownCopied')"
        color="var(--muted)"
      />
      <slot name="drawerActions" />
    </header>

    <main class="assistant-postmortem-body">
      <p v-if="loading" class="assistant-postmortem-state" role="status">{{ t('assistant.loadingPostmortem') }}</p>
      <div v-else-if="notFound" class="assistant-postmortem-state" role="alert">
        <strong>{{ t('assistant.postmortemNotFound') }}</strong>
      </div>
      <div v-else-if="error" class="assistant-postmortem-state assistant-postmortem-error" role="alert">
        <p>{{ t('assistant.loadPostmortemFailed', { error }) }}</p>
        <button type="button" @click="load">{{ t('common.retry') }}</button>
      </div>
      <template v-else-if="postmortem">
        <section class="assistant-postmortem-metadata" :aria-label="t('assistant.postmortemMetadata')">
          <p v-if="postmortem.summary" class="assistant-postmortem-summary">{{ postmortem.summary }}</p>
          <dl>
            <div v-if="postmortem.incident_started_at">
              <dt>{{ t('assistant.incidentStarted') }}</dt>
              <dd><time :datetime="postmortem.incident_started_at">{{ formatDate(postmortem.incident_started_at) }}</time></dd>
            </div>
            <div v-if="postmortem.incident_ended_at">
              <dt>{{ t('assistant.incidentEnded') }}</dt>
              <dd><time :datetime="postmortem.incident_ended_at">{{ formatDate(postmortem.incident_ended_at) }}</time></dd>
            </div>
            <div v-if="postmortem.resources.length > 0" class="assistant-postmortem-resources">
              <dt>{{ t('assistant.affectedResources') }}</dt>
              <dd>
                <span v-for="resource in postmortem.resources" :key="`${resource.stack}/${resource.service}`">
                  {{ resourceLabel(resource.stack, resource.service) }}
                </span>
              </dd>
            </div>
            <div>
              <dt>{{ t('common.created') }}</dt>
              <dd><time :datetime="postmortem.created_at">{{ formatDate(postmortem.created_at) }}</time></dd>
            </div>
            <div>
              <dt>{{ t('common.updated') }}</dt>
              <dd><time :datetime="postmortem.updated_at">{{ formatDate(postmortem.updated_at) }}</time></dd>
            </div>
          </dl>
          <button type="button" class="assistant-postmortem-source" @click="emit('openChat', postmortem.source_chat_id)">
            {{ t('assistant.openSourceChat') }}
          </button>
        </section>
        <article class="assistant-chat-markdown assistant-postmortem-markdown" v-html="renderAssistantMarkdown(postmortem.markdown)" />
      </template>
    </main>
  </div>
</template>

<style scoped>
.assistant-postmortem {
  min-width: 0;
  min-height: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
}

.assistant-postmortem-header {
  min-width: 0;
  min-height: 62px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--border-default);
}

.assistant-postmortem-back {
  width: 36px;
  height: 36px;
  flex: 0 0 36px;
  display: grid;
  place-items: center;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text);
}

.assistant-postmortem-back:hover {
  background: var(--surface-hover);
}

.assistant-postmortem-back:focus-visible,
.assistant-postmortem-source:focus-visible,
.assistant-postmortem-error button:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 2px;
}

.assistant-postmortem-back svg {
  width: 19px;
  height: 19px;
  fill: none;
  stroke: currentColor;
  stroke-linecap: round;
  stroke-linejoin: round;
  stroke-width: 1.8;
}

.assistant-postmortem-heading {
  min-width: 0;
  flex: 1;
}

.assistant-postmortem-heading > span {
  display: block;
  color: var(--muted);
  font-size: 0.68rem;
  line-height: 1.1;
}

.assistant-postmortem-heading h2 {
  margin: 2px 0 0;
  overflow: hidden;
  font-size: 0.94rem;
  line-height: 1.2;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.assistant-postmortem-body {
  min-width: 0;
  min-height: 0;
  flex: 1;
  overflow: auto;
  padding: 14px 16px 24px;
}

.assistant-postmortem-state {
  margin: 24px 0;
  color: var(--muted);
  text-align: center;
}

.assistant-postmortem-error p {
  margin: 0 0 10px;
  color: var(--error);
}

.assistant-postmortem-error button {
  border: 1px solid var(--border-default);
  border-radius: 6px;
  background: var(--surface-control);
  color: var(--text);
  padding: 7px 12px;
  font: inherit;
}

.assistant-postmortem-metadata {
  min-width: 0;
  margin-bottom: 18px;
  padding: 11px 12px;
  border: 1px solid var(--border-default);
  border-radius: 8px;
  background: var(--surface-control);
}

.assistant-postmortem-summary {
  margin: 0 0 9px;
  overflow-wrap: anywhere;
  color: var(--text);
  font-size: 0.82rem;
  line-height: 1.4;
}

.assistant-postmortem-metadata dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px 14px;
  margin: 0;
}

.assistant-postmortem-metadata dl > div {
  min-width: 0;
}

.assistant-postmortem-metadata dt {
  color: var(--muted);
  font-size: 0.68rem;
}

.assistant-postmortem-metadata dd {
  margin: 2px 0 0;
  overflow-wrap: anywhere;
  color: var(--text);
  font-size: 0.76rem;
  line-height: 1.35;
}

.assistant-postmortem-resources {
  grid-column: 1 / -1;
}

.assistant-postmortem-resources dd {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.assistant-postmortem-resources span {
  max-width: 100%;
  overflow-wrap: anywhere;
  border-radius: 4px;
  background: var(--accent-muted);
  color: var(--accent-strong);
  padding: 2px 5px;
  font-family: "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.69rem;
}

.assistant-postmortem-source {
  margin-top: 10px;
  border: 0;
  background: transparent;
  color: var(--interactive-primary);
  padding: 0;
  font: inherit;
  font-size: 0.77rem;
  font-weight: 600;
}

.assistant-postmortem-source:hover {
  text-decoration: underline;
}

.assistant-postmortem-markdown {
  min-width: 0;
  overflow-wrap: anywhere;
  color: var(--text);
  font-size: 0.86rem;
}

@media (max-width: 640px) {
  .assistant-postmortem-header {
    padding-inline: 8px;
  }

  .assistant-postmortem-body {
    padding-inline: 12px;
  }

  .assistant-postmortem-metadata dl {
    grid-template-columns: minmax(0, 1fr);
  }

  .assistant-postmortem-resources {
    grid-column: auto;
  }
}
</style>
