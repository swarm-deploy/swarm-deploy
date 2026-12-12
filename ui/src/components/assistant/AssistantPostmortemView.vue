<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";

import { getAssistantPostmortem } from "../../api/assistant";
import { ApiError } from "../../api/client";
import type { AssistantPostmortem } from "../../api/types";
import { enumLabel, formatNumber, t } from "../../i18n";
import { renderAssistantMarkdown } from "../../utils/assistantMarkdown";
import { triggerBlobDownload } from "../../utils/download";
import { formatDate } from "../../utils/format";
import AppCopyButton from "../common/AppCopyButton.vue";
import AppStatusBadge from "../common/AppStatusBadge.vue";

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

const statusVariants = {
  unknown: "neutral",
  planned: "neutral",
  in_progress: "info",
  completed: "success",
} as const;

const duration = computed(() => {
  const { incident_started_at: start, incident_ended_at: end } = postmortem.value ?? {};
  if (!start || !end) return "";
  const ms = Date.parse(end) - Date.parse(start);
  if (!Number.isFinite(ms) || ms < 0) return "";
  if (ms < 1000) return t("common.ms", { count: formatNumber(ms) });

  const hours = Math.floor(ms / 3_600_000);
  const minutes = Math.floor(ms / 60_000) % 60;
  const seconds = Math.floor(ms / 1000) % 60;
  return [
    hours && t("common.hoursCompact", { count: formatNumber(hours) }),
    minutes && t("common.minutesCompact", { count: formatNumber(minutes) }),
    seconds && t("common.secondsCompact", { count: formatNumber(seconds) }),
  ].filter(Boolean).join(" ");
});

function downloadMarkdown(report: AssistantPostmortem) {
  const blob = new Blob([report.markdown], { type: "text/markdown;charset=utf-8" });
  triggerBlobDownload(blob, `postmortem-${report.id}.md`);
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
      <article v-else-if="postmortem" class="report">
        <div
          v-if="postmortem.summary.trim()"
          class="assistant-chat-markdown assistant-postmortem-summary"
          v-html="renderAssistantMarkdown(postmortem.summary)"
        />
        <div v-if="postmortem.resources.length" class="assistant-postmortem-resources">
          <div class="caption">{{ t('assistant.affectedResources') }}</div>
          <div class="links">
            <template v-for="{ stack, service } in postmortem.resources" :key="`${stack}/${service}`">
              <RouterLink v-if="stack && service" :to="{ name: 'service-details', params: { stack, service } }">
                {{ stack }}/{{ service }}
              </RouterLink>
              <RouterLink v-else-if="stack" :to="{ name: 'stack-details', params: { stack } }">{{ stack }}</RouterLink>
              <code v-else>{{ service }}</code>
            </template>
          </div>
        </div>
        <dl v-if="postmortem.incident_started_at || postmortem.incident_ended_at" class="period">
          <div v-if="postmortem.incident_started_at">
            <dt>{{ t('assistant.incidentStarted') }}</dt>
            <dd><time :datetime="postmortem.incident_started_at">{{ formatDate(postmortem.incident_started_at) }}</time></dd>
          </div>
          <div v-if="postmortem.incident_ended_at">
            <dt>{{ t('assistant.incidentEnded') }}</dt>
            <dd><time :datetime="postmortem.incident_ended_at">{{ formatDate(postmortem.incident_ended_at) }}</time></dd>
          </div>
          <div v-if="duration">
            <dt>{{ t('common.duration') }}</dt>
            <dd>{{ duration }}</dd>
          </div>
        </dl>

        <section v-if="postmortem.impact.trim()">
          <h3>{{ t('assistant.postmortemImpact') }}</h3>
          <div class="assistant-chat-markdown" v-html="renderAssistantMarkdown(postmortem.impact)" />
        </section>
        <section v-if="postmortem.root_cause.trim()">
          <h3>{{ t('assistant.postmortemRootCause') }}</h3>
          <div class="assistant-chat-markdown" v-html="renderAssistantMarkdown(postmortem.root_cause)" />
        </section>
        <section v-if="postmortem.resolution.trim()">
          <h3>{{ t('assistant.postmortemResolution') }}</h3>
          <div class="assistant-chat-markdown" v-html="renderAssistantMarkdown(postmortem.resolution)" />
        </section>
        <section v-if="postmortem.timeline.length">
          <h3>{{ t('assistant.postmortemTimeline') }}</h3>
          <ol class="timeline">
            <li v-for="(entry, index) in postmortem.timeline" :key="index">
              <time v-if="entry.at" :datetime="entry.at">{{ formatDate(entry.at) }}</time>
              <AppStatusBadge v-if="entry.assumption" variant="warning">{{ t('assistant.postmortemAssumption') }}</AppStatusBadge>
              <div class="assistant-chat-markdown" v-html="renderAssistantMarkdown(entry.description)" />
            </li>
          </ol>
        </section>
        <section v-if="postmortem.corrective_actions.length">
          <h3>{{ t('assistant.postmortemActions') }}</h3>
          <ul class="corrective-actions">
            <li v-for="(action, index) in postmortem.corrective_actions" :key="index">
              <AppStatusBadge :variant="statusVariants[action.status]">
                {{ enumLabel('assistant.postmortemStatus', action.status) }}
              </AppStatusBadge>
              <div class="action-body">
                <div class="assistant-chat-markdown" v-html="renderAssistantMarkdown(action.description)" />
                <div v-if="action.owner || action.due_at" class="action-details">
                  <span v-if="action.owner">{{ t('assistant.postmortemOwner', { owner: action.owner }) }}</span>
                  <time v-if="action.due_at" :datetime="action.due_at">
                    {{ t('assistant.postmortemDue', { date: formatDate(action.due_at) }) }}
                  </time>
                </div>
              </div>
            </li>
          </ul>
        </section>
        <section v-if="postmortem.references.alert_ids.length || postmortem.references.deployment_ids.length">
          <h3>{{ t('assistant.postmortemReferences') }}</h3>
          <div v-if="postmortem.references.alert_ids.length" class="links">
            <span class="caption">{{ t('alerts.tab') }}</span>
            <RouterLink
              v-for="id in postmortem.references.alert_ids" :key="id"
              :to="{ name: 'events', query: { tab: 'alerts', alert_id: id } }"
            >{{ id }}</RouterLink>
          </div>
          <div v-if="postmortem.references.deployment_ids.length" class="links">
            <span class="caption">{{ t('deployments.title') }}</span>
            <RouterLink
              v-for="id in postmortem.references.deployment_ids" :key="id"
              :to="{ name: 'deployments', query: { deployment_id: id } }"
            >{{ id }}</RouterLink>
          </div>
        </section>

      </article>
    </main>
    <footer v-if="postmortem && !loading && !error && !notFound" class="assistant-postmortem-footer">
      <div>
        <div>{{ t('common.created') }} <time :datetime="postmortem.created_at">{{ formatDate(postmortem.created_at) }}</time></div>
        <div v-if="postmortem.updated_at !== postmortem.created_at">
          {{ t('common.updated') }} <time :datetime="postmortem.updated_at">{{ formatDate(postmortem.updated_at) }}</time>
        </div>
      </div>
      <div class="assistant-postmortem-actions">
        <AppCopyButton
          :value="postmortem.markdown"
          :label="t('assistant.copyPostmortemMarkdown')"
          :copied-label="t('assistant.postmortemMarkdownCopied')"
          color="var(--muted)"
        />
        <button
          type="button"
          class="assistant-icon-button"
          :aria-label="t('assistant.downloadPostmortemMarkdown')"
          :title="t('assistant.downloadPostmortemMarkdown')"
          @click="downloadMarkdown(postmortem)"
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5" />
          </svg>
        </button>
        <button
          type="button"
          class="assistant-icon-button assistant-postmortem-source"
          :aria-label="t('assistant.openSourceChat')"
          :title="t('assistant.openSourceChat')"
          @click="emit('openChat', postmortem.source_chat_id)"
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M5 5h14v11H9l-4 3V5Z" />
            <path d="M8 9h8M8 12h5" />
          </svg>
        </button>
      </div>
    </footer>
  </div>
</template>

<style scoped>
.assistant-postmortem {
  min-width: 0;
  min-height: 0;
  flex: 1;
  container-type: inline-size;
  display: flex;
  flex-direction: column;
}

.assistant-postmortem-header {
  min-width: 0;
  min-height: 62px;
  flex: none;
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

.assistant-postmortem-header :focus-visible,
.assistant-postmortem-actions :focus-visible,
.links a:focus-visible,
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
  overflow-wrap: anywhere;
  font-size: 0.94rem;
  line-height: 1.2;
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

.report {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 16px;
  overflow-wrap: anywhere;
  color: var(--text);
  font-size: 0.86rem;
  line-height: 1.45;
}

.report h3 {
  margin: 0 0 5px;
  font-size: 0.94rem;
}

.caption,
.period dt,
.timeline time,
.action-details,
.assistant-postmortem-footer {
  color: var(--muted);
  font-size: 0.75rem;
}

.period,
.action-details,
.corrective-actions li,
.assistant-postmortem-footer,
.links {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
}

.period {
  margin: 0;
  gap: 8px 22px;
  font-size: 0.8rem;
}

.period dd {
  margin: 2px 0 0;
}

.links {
  align-items: center;
  gap: 6px;
  margin-top: 4px;
}

.links a {
  max-width: 100%;
  border-radius: 4px;
  background: var(--accent-muted);
  color: var(--accent-strong);
  padding: 2px 5px;
  font-family: "JetBrains Mono", ui-monospace, monospace;
  font-size: 0.75rem;
  text-decoration: none;
}

.links a:hover {
  text-decoration: underline;
}

.timeline,
.corrective-actions {
  list-style: none;
  padding: 0;
  margin: 0;
}

.timeline li {
  position: relative;
  padding-left: 18px;
}

.timeline li:not(:last-child) {
  padding-bottom: 10px;
}

.timeline li:not(:last-child)::before {
  content: "";
  position: absolute;
  left: 4px;
  top: 10px;
  bottom: -10px;
  border-left: 1px solid var(--border-default);
}

.timeline li::after {
  content: "";
  position: absolute;
  left: 1px;
  top: 7px;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--accent-strong);
}

.timeline time {
  margin-right: 8px;
  font-variant-numeric: tabular-nums;
}

.report .app-status-badge {
  font-size: 0.72rem;
  padding: 3px 7px;
}

.corrective-actions li {
  align-items: flex-start;
  gap: 4px 8px;
}

.corrective-actions li + li {
  margin-top: 10px;
}

.action-body {
  flex: 1 1 180px;
  min-width: 0;
}

.assistant-postmortem-footer {
  justify-content: space-between;
  align-items: center;
  border-top: 1px solid var(--border-default);
  flex: none;
  padding: 12px 16px;
}

.assistant-postmortem-actions {
  display: flex;
  flex: none;
  align-items: center;
  gap: 4px;
}

@container (max-width: 460px) {
  .assistant-postmortem-header {
    padding-inline: 8px;
    gap: 4px;
    flex-wrap: wrap;
  }

  .assistant-postmortem-heading {
    display: contents;
  }

  .assistant-postmortem-heading > span {
    flex: 1;
    font-size: 0.78rem;
  }

  .assistant-postmortem-heading h2 {
    order: 1;
    flex-basis: 100%;
    padding: 0 4px;
  }

  .assistant-postmortem-body {
    padding-inline: 12px;
  }
}
</style>
