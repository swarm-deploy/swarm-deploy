<script setup lang="ts">
import { computed, nextTick, ref, watch } from "vue";
import yaml from "@speed-highlight/core/languages/yaml.js";
import { tokenizeWith } from "@speed-highlight/core/tokenize";
import type { DeploymentTimelineEvent, DeploymentTimelineResponse, Deployment, DeploymentChange, DeploymentInitJobExecution } from "../api/types";
import NodeEventDetailsDrawer from "../components/cluster/NodeEventDetailsDrawer.vue";
import AppButton from "../components/common/AppButton.vue";
import AppCopyButton from "../components/common/AppCopyButton.vue";
import AppDrawer from "../components/common/AppDrawer.vue";
import AppInfoPopover from "../components/common/AppInfoPopover.vue";
import AppPanel from "../components/common/AppPanel.vue";
import AppStatusBadge from "../components/common/AppStatusBadge.vue";
import AppTable from "../components/common/AppTable.vue";
import AppTabs from "../components/common/AppTabs.vue";
import DeploymentIcon from "../components/overview/DeploymentIcon.vue";
import { formatNumber, t } from "../i18n";
import { journalSeverityVariant, journalTimelineEventTitle, journalReasonLabel } from "../utils/clusterJournal";
import { copyText } from "../utils/clipboard";
import { deploymentPhase, deploymentStatus } from "../utils/deployments";
import { formatDate, shortCommitHash } from "../utils/format";

type DetailsTab = "attempts" | "changes" | "configuration";
type Drawer = "commit" | "assistant" | null;
type TimelineRecord = {
  key: string;
  at: string;
  kind: "attempt-start" | "attempt-end" | "job-start" | "job-end" | "stage" | "journal";
  source: string;
  action: string;
  level: "success" | "error" | "warning" | "info" | "neutral";
  outcome?: string;
  job?: DeploymentInitJobExecution;
  event?: DeploymentTimelineEvent;
  targets?: string[];
  skipped?: string[];
};
type PlanRecord = {
  key: string;
  label: string;
  detail: string;
  status: string;
};
const props = defineProps<{
  selectedNumber: number;
  deployment: Deployment;
  evidence: DeploymentTimelineResponse | null;
  evidenceLoading?: boolean;
  evidenceError?: string;
  loadLogs: (attemptID: string, ordinal: number) => Promise<string> | string;
  openCommit?: () => void;
  explainError?: (prompt: string) => void;
  assistantEnabled?: boolean;
  refreshing?: boolean;
  refreshError?: string;
  mockCommit?: { author: string; message: string; at: string };
  mockTimeZone?: string;
}>();
const deployment = computed(() => props.deployment);
const emit = defineEmits<{ "update:selectedNumber": [value: number]; retryEvidence: []; refresh: [] }>();
const tab = ref<DetailsTab>("attempts");
const tabs = computed(() => [
  { value: "attempts", label: t("deployments.attempts"), id: "attempt-v2-attempts-tab", panelId: "attempt-v2-attempts-panel" },
  { value: "changes", label: t("deployments.changes"), id: "attempt-v2-changes-tab", panelId: "attempt-v2-changes-panel" },
  { value: "configuration", label: t("deployments.configuration"), id: "attempt-v2-configuration-tab", panelId: "attempt-v2-configuration-panel" },
]);
function selectTab(value: string) {
  if (value === "attempts" || value === "changes" || value === "configuration") tab.value = value;
}
const attempts = computed(() => [...deployment.value.attempts].sort((a, b) => b.number - a.number));
const selected = computed(() => attempts.value.find(a => a.number === props.selectedNumber) ?? attempts.value[0]);
const selectedIndex = computed(() => attempts.value.findIndex(a => a.id === selected.value.id));
const attemptTrack = ref<HTMLElement | null>(null);
function moveAttempt(offset: number) {
  const target = attempts.value[selectedIndex.value + offset];
  if (target) emit("update:selectedNumber", target.number);
}
function revealSelectedAttempt() {
  void nextTick(() => {
    const track = attemptTrack.value;
    const active = track?.querySelector<HTMLElement>('[aria-pressed="true"]');
    if (!track || !active) return;
    const left = active.offsetLeft;
    const right = left + active.offsetWidth;
    if (left < track.scrollLeft) track.scrollLeft = left;
    else if (right > track.scrollLeft + track.clientWidth) track.scrollLeft = right - track.clientWidth;
  });
}
const drawer = ref<Drawer>(null);
const selectedEvent = ref<DeploymentTimelineEvent | null>(null);
const eventNodes = computed(() => selectedEvent.value?.node_id && selectedEvent.value.node_name
  ? [{ id: selectedEvent.value.node_id, hostname: selectedEvent.value.node_name }] : []);
const jobs = computed(() => selected.value.init_jobs);
const openLogs = ref<Record<string, boolean>>({});
const logs = ref<Record<string, { text?: string; loading?: boolean; error?: string }>>({});
function logKey(job: DeploymentInitJobExecution) { return `${selected.value.id}:${job.ordinal}`; }
async function toggleLogs(job: DeploymentInitJobExecution) {
  if (!job.logs_available) return;
  const key = logKey(job);
  openLogs.value[key] = !openLogs.value[key];
  if (openLogs.value[key] && logs.value[key]?.text === undefined && !logs.value[key]?.loading) {
    await readLogs(job);
  }
}
async function readLogs(job: DeploymentInitJobExecution) {
  const key = logKey(job);
  const attemptID = selected.value.id;
  logs.value[key] = { loading: true };
  try {
    logs.value[key] = { text: await props.loadLogs(attemptID, job.ordinal) };
  } catch (error) {
    logs.value[key] = { error: error instanceof Error ? error.message : t("deployments.logsUnavailable") };
  }
}
function logFor(job: DeploymentInitJobExecution) { return logs.value[logKey(job)]?.text ?? ""; }
watch(() => props.selectedNumber, revealSelectedAttempt);
watch(tab, value => { if (value === "attempts") revealSelectedAttempt(); });
const executionPlan = computed<PlanRecord[]>(() => {
  const attempt = selected.value;
  const jobResults = new Map(attempt.init_jobs.map(job => [job.ordinal, job.status]));
  return [
    ...(attempt.planned_init_jobs ?? []).map(job => ({
      key: `job:${job.ordinal}`,
      label: `${t("deploymentMock.initStage")}: ${job.job_name}`,
      detail: job.service_name,
      status: jobResults.get(job.ordinal) ?? "planned",
    })),
    {
      key: "apply",
      label: deploymentPhase("apply"),
      detail: attempt.target_services?.length
        ? t("deploymentMock.applyTargets", { services: attempt.target_services.join(", ") })
        : t("deploymentMock.noApplyTargets"),
      status: attempt.apply_status,
    },
    {
      key: "verification",
      label: deploymentPhase("verification"),
      detail: t("deploymentMock.verificationIntent"),
      status: attempt.verification_status,
    },
    {
      key: "cleanup",
      label: deploymentPhase("cleanup"),
      detail: t("deploymentMock.cleanupIntent"),
      status: attempt.cleanup_status,
    },
  ];
});
const attemptEvidence = computed(() => (props.evidence?.events ?? []).filter(event =>
  event.attempt_id === selected.value.id));
const events = computed(() => attemptEvidence.value.filter(event =>
  event.runtime_action !== undefined || event.kind === "stage_started" || event.kind === "stage_finished"));
const runtimeEvents = computed(() => events.value.filter(event => event.runtime_action !== undefined));
function journalDiagnostic(event: DeploymentTimelineEvent): string {
  const reason = event.journal_reason || event.diagnostic_code;
  // Keep unclassified diagnostic details, but avoid repeating a localized title.
  return reason && !journalReasonLabel(reason) ? reason : event.diagnostic_detail || "";
}
// Persisted attempt/job timestamps remain visible even if the bounded
// aggregation response omits lifecycle records. Runtime evidence is scoped
// exclusively by the backend builder, never by a client-side time heuristic.
const timeline = computed<TimelineRecord[]>(() => {
  const attempt = selected.value;
  const start = attemptEvidence.value.find(event => event.kind === "attempt_started");
  const rows: TimelineRecord[] = [{
    key: `${attempt.id}:start`, at: attempt.started_at, kind: "attempt-start",
    source: t("deploymentMock.swarmDeploySource"), action: t("deploymentMock.attemptStarted", { number: attempt.number }), level: "info",
    targets: start?.target_services, skipped: start?.skipped_services,
  }];
  for (const job of jobs.value) {
    rows.push({
      key: `${attempt.id}:job:${job.ordinal}:start`, at: job.started_at, kind: "job-start",
      source: t("deploymentMock.swarmDeploySource"), action: t("deploymentMock.initJobStarted"), level: "info", job,
    });
    if (job.finished_at && !job.finished_at.startsWith("0001-")) rows.push({
      key: `${attempt.id}:job:${job.ordinal}:end`, at: job.finished_at, kind: "job-end",
      source: t("deploymentMock.swarmDeploySource"), action: t("deploymentMock.initJobFinished"), level: variant(job.status), outcome: job.status, job,
    });
  }
  for (const event of events.value) {
    const stage = event.stage ? deploymentPhase(event.stage) : "";
    const stageEvent = event.kind === "stage_started" || event.kind === "stage_finished";
    rows.push({
      key: event.id, at: event.occurred_at, kind: stageEvent ? "stage" : "journal",
      source: stageEvent ? t("deploymentMock.swarmDeploySource") : t("deploymentMock.nodeJournalSource"),
      action: stageEvent
        ? t(event.kind === "stage_started" ? "deploymentMock.stageStarted" : "deploymentMock.stageFinished", { stage })
        : journalTimelineEventTitle(event),
      level: journalSeverityVariant(event.severity),
      outcome: event.kind === "stage_finished" ? event.stage_status : undefined,
      event,
    });
  }
  if (attempt.finished_at) rows.push({
    key: `${attempt.id}:end`, at: attempt.finished_at, kind: "attempt-end",
    source: t("deploymentMock.swarmDeploySource"), action: t("deploymentMock.attemptFinished", { number: attempt.number }), level: variant(attempt.status), outcome: attempt.status,
  });
  return rows.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
});
const errorCount = computed(() => timeline.value.filter(row => row.level === "error").length);
function variant(status: string): "success" | "error" | "info" | "warning" | "neutral" {
  return status === "succeeded" ? "success" : status === "failed" ? "error" : status === "running" ? "info" : status === "interrupted" ? "error" : "neutral";
}
function stageLabel(status: string) {
  if (status === "planned") return t("deploymentMock.planned");
  return status === "skipped" ? t("deploymentMock.skippedStage") : deploymentStatus(status);
}
const zone = computed(() => props.mockTimeZone || Intl.DateTimeFormat().resolvedOptions().timeZone);
function clock(raw?: string) { return raw ? formatDate(raw, { timeZone: zone.value, hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" }) : "—"; }
function duration(ms?: number) {
  if (ms == null) return "—";
  const seconds = Math.round(ms / 1000);
  return seconds < 60 ? t("common.seconds", { count: formatNumber(seconds) }) : t("deploymentMock.durationMinutes", { m: Math.floor(seconds / 60), s: String(seconds % 60).padStart(2, "0") });
}
function date(raw?: string) {
  return raw ? formatDate(raw, { timeZone: zone.value, day: "2-digit", month: "2-digit", year: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" }) : "—";
}
function openEvent(event: DeploymentTimelineEvent) { selectedEvent.value = event; }
const diagnostic = computed(() => selected.value.diagnostic || selected.value.reason || t("deployments.noDiagnostics"));
const prompt = computed(() => t("assistant.explainDeploymentPrompt", {
  deployment: deployment.value.id, stack: deployment.value.stack,
  services: (deployment.value.services ?? []).map(s => s.name).join(", "),
  diagnostic: diagnostic.value,
}));
const copied = ref("");
async function copy(value: string, key: string) {
  await copyText(value); copied.value = key;
  window.setTimeout(() => { if (copied.value === key) copied.value = ""; }, 1200);
}
// These are the existing modal's desired-state sections, not a runtime diff.
function resourceOperation(changes: DeploymentChange[]) {
  const hasIdentity = changes.some(change => change.field === "name" || change.field === "definition");
  if (hasIdentity && changes.every(change => change.operation === "added")) return "added";
  if (hasIdentity && changes.every(change => change.operation === "removed")) return "removed";
  return "modified";
}
function resourceIcon(type: string): "service" | "network" | "secret" | "config" | "volume" | "stack" {
  const normalized = type.toLowerCase().replace(/s$/, "");
  return normalized === "network" || normalized === "secret" || normalized === "config" || normalized === "volume" || normalized === "service" ? normalized : "stack";
}
function resourceLabel(type: string) {
  const labels = { service: "common.service", network: "common.network", secret: "common.secret", config: "common.config", volume: "deployments.resourceVolume", stack: "deployments.resourceStack" };
  return t(labels[resourceIcon(type)]);
}
const groups = computed(() => {
  const byResource = new Map<string, { type: string; name: string; changes: DeploymentChange[] }>();
  for (const change of deployment.value.changes) {
    const key = JSON.stringify([change.resourceType, change.resourceName]);
    if (!byResource.has(key)) byResource.set(key, { type: change.resourceType, name: change.resourceName, changes: [] });
    byResource.get(key)!.changes.push(change);
  }
  return [...byResource.values()].map(group => ({ ...group, operation: resourceOperation(group.changes) }));
});
const basisLabel = computed(() => ({ successful_baseline: "deployments.basisSuccessful", last_attempt: "deployments.basisAttempted", observed_state: "deployments.basisObserved", none: "deployments.basisMissing" }[deployment.value.comparison_basis] ?? "deployments.basisMissing"));
const changeCounts = computed(() => {
  const { added, changed, removed, redacted } = deployment.value.summary;
  const changes = t("deployments.changeCounts", { added, changed, removed });
  return redacted > 0 ? t("deployments.maskedCount", { changes, masked: redacted }) : changes;
});
const configuration = computed(() => deployment.value.configuration_yaml ?? "");
const yamlTokens = computed(() => {
  const tokens: { text: string; token: string }[] = [];
  tokenizeWith(configuration.value, yaml, (text, token) => tokens.push({ text, token: token ?? "" }));
  return tokens;
});
function displayValue(raw: string | undefined, redacted: boolean) { return redacted ? "****" : raw === "" ? t("deployments.emptyString") : raw ?? "—"; }
function changeLabel(field: string) { return field === "deploy.replicas" ? t("common.replicas") : field; }
function changeSections(changes: DeploymentChange[]) {
  const sections = new Map<string, DeploymentChange[]>();
  for (const change of changes) {
    const root = change.field.split(/[.[]/, 1)[0];
    const section = ({ deploy: "deploySection", environment: "environment", ports: "ports", volumes: "volumes" } as Record<string, string>)[root] ?? "general";
    sections.set(section, [...(sections.get(section) ?? []), change]);
  }
  return [...sections.entries()];
}
</script>

<template>
  <div class="attempt-page">
    <header class="attempt-header">
      <div class="attempt-heading">
        <DeploymentIcon name="stack" class="attempt-heading-icon" />
        <div class="attempt-heading-content">
          <div class="attempt-eyebrow"><RouterLink :to="{ name: 'deployments' }" class="service-inline-link">{{ t("deployments.title") }}</RouterLink></div>
          <div class="attempt-title-row">
            <h1><RouterLink v-if="deployment.stack" class="attempt-stack-link" :to="{name:'stack-details', params:{stack:deployment.stack}}">{{ deployment.stack }}</RouterLink><span v-else>{{ t("deployments.deployment") }}</span></h1>
            <AppStatusBadge :variant="variant(deployment.status)" filled>{{ deploymentStatus(deployment.status) }}</AppStatusBadge>
            <button v-if="deployment.commit" type="button" class="attempt-link heading-commit mono" :title="mockCommit?.message || deployment.commit" :aria-label="t('deployments.openCommit',{commit:deployment.commit})" @click="openCommit ? openCommit() : drawer = 'commit'"><DeploymentIcon name="commit" />{{ shortCommitHash(deployment.commit) }}<svg class="attempt-arrow" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path d="M4 12 12 4M5 4h7v7" /></svg></button>
          </div>
        </div>
      </div>
      <AppButton v-if="!mockTimeZone" variant="secondary" compact :disabled="refreshing" @click="emit('refresh')">{{ t("deployments.refreshDetails") }}</AppButton>
    </header>
    <p v-if="refreshError" role="alert" class="meta">{{ refreshError }}</p>

    <AppTabs class="attempt-tabs" :model-value="tab" :tabs="tabs" :label="t('deployments.detailViews')" density="compact" @update:model-value="selectTab">
      <template #tab="{tab: item}">{{ item.label }} <span v-if="item.value === 'attempts'" class="count">{{ deployment.attempt_count }}</span></template>
    </AppTabs>

    <section v-if="tab === 'attempts' && attempts.length" id="attempt-v2-attempts-panel" role="tabpanel" aria-labelledby="attempt-v2-attempts-tab" class="attempt-layout">
      <AppPanel class="attempt-main detail-section" content-class="attempt-content">
        <template #header>
          <div class="attempt-panel-heading">
            <h2>{{ t("deploymentMock.execution", { number: selected.number }) }} <span v-if="errorCount" class="journal-errors">{{ t("deploymentMock.errorCount", {count:errorCount}) }}</span></h2>
          </div>
          <div v-if="attempts.length > 1" class="attempt-carousel" role="group" :aria-label="t('deploymentMock.attemptCarousel')" @keydown.left.prevent="moveAttempt(-1)" @keydown.right.prevent="moveAttempt(1)">
            <AppButton class="carousel-arrow carousel-newer" variant="secondary" compact :disabled="selectedIndex === 0" :aria-label="t('deploymentMock.newerAttempt')" :title="t('deploymentMock.newerAttempt')" @click="moveAttempt(-1)">
              <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="m12 4-6 6 6 6" /></svg>
            </AppButton>
            <div ref="attemptTrack" class="attempt-carousel-track">
              <button v-for="attempt in attempts" :key="attempt.id" class="attempt-choice" :class="{active: attempt.id === selected.id}" :aria-pressed="attempt.id === selected.id" type="button" @click="emit('update:selectedNumber', attempt.number)">
                <span class="attempt-choice-top"><strong>{{ t("deploymentMock.attemptNumber", {number: attempt.number}) }}</strong><AppStatusBadge :variant="variant(attempt.status)" dot>{{ deploymentStatus(attempt.status) }}</AppStatusBadge></span>
                <span class="meta">{{ clock(attempt.started_at) }} – {{ clock(attempt.finished_at) }} · {{ duration(attempt.duration_ms) }}</span>
              </button>
            </div>
            <AppButton class="carousel-arrow carousel-older" variant="secondary" compact :disabled="selectedIndex === attempts.length - 1" :aria-label="t('deploymentMock.olderAttempt')" :title="t('deploymentMock.olderAttempt')" @click="moveAttempt(1)">
              <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="m8 4 6 6-6 6" /></svg>
            </AppButton>
            <span class="sr-only" aria-live="polite">{{ t("deploymentMock.attemptNumber", {number:selected.number}) }} · {{ deploymentStatus(selected.status) }}</span>
          </div>
          <div class="timeline-range meta"><span>{{ mockTimeZone ? "UTC+3" : zone }}</span><AppInfoPopover id="a4-timeline-info" :label="t('deploymentMock.timelineEvidence')">{{ t("deploymentMock.noInventedStageTimes") }} {{ t("deploymentMock.correlationCaveat") }}</AppInfoPopover></div>
        </template>
        <section class="execution-plan" aria-labelledby="execution-plan-title">
          <div class="execution-plan-heading">
            <div><h3 id="execution-plan-title">{{ t("deploymentMock.executionPlan") }}</h3><p class="meta">{{ t("deploymentMock.executionPlanDescription") }}</p></div>
            <span class="timeline-source">{{ t("deploymentMock.swarmDeploySource") }}</span>
          </div>
          <ol class="execution-plan-list">
            <li v-for="step in executionPlan" :key="step.key" class="execution-plan-step">
              <span class="execution-plan-marker" aria-hidden="true"></span>
              <div><strong>{{ step.label }}</strong><small class="meta">{{ step.detail }}</small></div>
              <AppStatusBadge :variant="variant(step.status)" dot>{{ stageLabel(step.status) }}</AppStatusBadge>
            </li>
          </ol>
          <p v-if="selected.skipped_services?.length" class="meta execution-plan-skipped">{{ t("deploymentMock.skippedTargets", { services: selected.skipped_services.join(", ") }) }}</p>
        </section>
        <div class="execution-facts-heading"><h3>{{ t("deploymentMock.executionFacts") }}</h3><span class="count">{{ timeline.length }}</span></div>
        <ol class="execution-timeline" :aria-label="t('deploymentMock.timelineTitle', {number:selected.number})">
          <li v-for="row in timeline" :key="row.key" :data-kind="row.kind" :class="['timeline-record', 'timeline-record--' + row.level]">
            <time class="timeline-clock mono" :datetime="row.at">{{ clock(row.at) }}</time>
            <span class="timeline-marker" aria-hidden="true"></span>
            <div class="timeline-event">
              <span class="timeline-source"><span>{{ row.source }}</span></span>
              <div class="timeline-event-detail">
                <span class="timeline-action">{{ row.action }}</span>
                <AppStatusBadge v-if="row.outcome" :variant="row.level === 'error' ? 'neutral' : row.level">{{ deploymentStatus(row.outcome) }}</AppStatusBadge>
                <span v-if="row.kind === 'journal' && row.event" class="sr-only">{{ t("cluster.nodeEvents.severities." + row.event.severity) }}</span>
                <small v-if="row.event && journalDiagnostic(row.event)" class="event-reason">{{ journalDiagnostic(row.event) }}</small>
              </div>
            </div>
            <div class="timeline-resource">
              <template v-if="row.job"><span class="meta mono">#{{ row.job.ordinal }}</span><strong>{{ row.job.job_name }}</strong><span class="meta">{{ row.job.service_name }}</span><span v-if="row.kind === 'job-end'" class="meta">{{ duration(Date.parse(row.job.finished_at)-Date.parse(row.job.started_at)) }}</span></template>
              <template v-else-if="row.kind === 'attempt-start'"><span v-if="row.targets?.length" class="meta">{{ t("deploymentMock.targets", { services: row.targets.join(", ") }) }}</span><span v-if="row.skipped?.length" class="meta">{{ t("deploymentMock.skippedTargets", { services: row.skipped.join(", ") }) }}</span></template>
              <template v-else-if="row.kind === 'journal' && row.event"><span v-if="row.event.node_name || row.event.node_id" class="meta">{{ row.event.node_name || row.event.node_id }}</span><span>{{ row.event.service_name }}</span><span v-if="row.event.task_id" class="meta mono">{{ row.event.task_id }}</span></template>
              <span v-else-if="row.kind === 'attempt-end'" class="meta">{{ duration(selected.duration_ms) }}</span>
            </div>
            <div class="timeline-actions">
              <template v-if="row.kind === 'job-end' && row.job">
                <span v-if="row.job.logs_truncated" class="log-truncated">{{ t("deploymentMock.logTruncated") }}</span>
                <AppButton v-if="row.job.logs_available" variant="secondary" compact :aria-expanded="Boolean(openLogs[logKey(row.job)])" :aria-label="t(openLogs[logKey(row.job)] ? 'deployments.hideJobLogs':'deployments.viewJobLogs', {job:row.job.job_name})" @click="toggleLogs(row.job)">{{ t(openLogs[logKey(row.job)] ? 'deployments.hideLogs' : 'deployments.viewLogs') }}</AppButton>
                <span v-else class="meta job-unavailable">{{ t("deployments.logsUnavailable") }}</span>
              </template>
              <button v-else-if="row.event?.journal_event_id" type="button" class="attempt-event-open" :aria-label="t('deploymentMock.openEvent')" :title="t('deploymentMock.details')" @click="openEvent(row.event)"><span aria-hidden="true">›</span></button>
            </div>
            <div v-if="row.kind === 'job-end' && row.job && openLogs[logKey(row.job)]" class="attempt-log timeline-expanded">
              <div class="attempt-log-bar"><span class="mono">{{ selected.id }} / {{ row.job.job_name }}</span><AppCopyButton v-if="logs[logKey(row.job)]?.text !== undefined" :value="logFor(row.job)" :label="t('common.copy')" /></div>
              <p v-if="logs[logKey(row.job)]?.loading" class="meta">{{ t("deployments.loadingLogs") }}</p><div v-else-if="logs[logKey(row.job)]?.error" role="alert">{{ logs[logKey(row.job)]?.error }} <AppButton compact @click="readLogs(row.job)">{{ t("common.retry") }}</AppButton></div><pre v-else-if="logFor(row.job)"><code>{{ logFor(row.job) }}</code></pre><p v-else class="meta">{{ t("deployments.logOutputEmpty") }}</p>
            </div>
            <div v-if="row.kind === 'attempt-end' && selected.status !== 'succeeded'" class="attempt-diagnostic timeline-expanded">
              <div class="attempt-panel-heading"><strong><DeploymentIcon name="failed" /> {{ t("deployments.diagnostics") }}</strong><div class="attempt-actions"><AppButton variant="secondary" compact :disabled="assistantEnabled === false" @click="explainError ? explainError(prompt) : drawer = 'assistant'">{{ t("assistant.explainDeploymentError") }}</AppButton><AppButton variant="secondary" compact @click="copy(diagnostic, 'diagnostic')">{{ copied === 'diagnostic' ? t("common.copied") : t("common.copy") }}</AppButton></div></div>
              <p v-if="selected.reason" class="mono">{{ t("deployments.diagnostic", {code:selected.reason}) }}</p>
              <pre>{{ diagnostic }}</pre>
            </div>
          </li>
        </ol>
        <p v-if="evidenceLoading" class="meta" role="status">{{ t("deployments.timelineLoading") }}</p>
        <p v-else-if="evidenceError" role="alert" class="meta">{{ evidenceError }} <AppButton compact @click="emit('retryEvidence')">{{ t("common.retry") }}</AppButton></p>
        <p v-else-if="evidence && (!evidence.completeness.journal_available || evidence.completeness.correlation_incomplete || evidence.completeness.truncated)" class="meta" role="status">{{ t("deployments.timelineIncomplete") }}</p>
        <p v-else-if="!runtimeEvents.length" class="attempt-observation meta">{{ t("deploymentMock.noAttemptEvents") }}</p>
      </AppPanel>

      <aside class="attempt-context">
        <section class="detail-section attempt-context-section" aria-labelledby="a4-deployment-title">
          <h3 id="a4-deployment-title">{{ t("deploymentMock.deploymentMetadata") }}</h3>
          <AppTable summary fixed class="attempt-metadata" :aria-label="t('deploymentMock.deploymentMetadata')">
            <tr><th scope="row">{{ t("deploymentMock.recordId") }}</th><td><span class="metadata-value mono">{{ deployment.id }} <AppCopyButton :value="deployment.id" :label="t('common.copy')" /></span></td></tr>
            <tr><th scope="row">{{ t("common.started") }}</th><td><time :datetime="deployment.started_at">{{ date(deployment.started_at) }}</time></td></tr>
            <tr><th scope="row">{{ t("common.finished") }}</th><td><time :datetime="deployment.finished_at">{{ date(deployment.finished_at) }}</time></td></tr>
            <tr><th scope="row">{{ t("common.duration") }}</th><td>{{ duration(deployment.duration_ms) }}</td></tr>
            <tr><th scope="row">{{ t("deployments.stage") }}</th><td>{{ deploymentPhase(deployment.phase) }}</td></tr>
          </AppTable>
        </section>
        <div class="attempt-context-id mono"><span>{{ selected.id }}</span><AppCopyButton :value="selected.id" :label="t('common.copy')" /></div>
      </aside>
    </section>

    <section v-else-if="tab === 'attempts'">
      <p class="meta">{{ t("deployments.noAttempts") }}</p>
      <p v-if="deployment.diagnostic" class="meta">{{ deployment.diagnostic }}</p>
    </section>
    <AppPanel v-else-if="tab === 'changes'" id="attempt-v2-changes-panel" role="tabpanel" aria-labelledby="attempt-v2-changes-tab" class="detail-section" content-class="attempt-detail-content">
      <div class="attempt-panel-heading"><h2>{{ t("deployments.desiredChanges") }} <AppInfoPopover id="a2-changes-info" :label="t('deployments.aboutChanges')">{{ t(basisLabel) }} {{ t("deployments.convergenceHint") }}</AppInfoPopover></h2><span class="meta">{{ changeCounts }}</span></div>
      <p class="meta">{{ t(basisLabel) }} {{ t("deployments.convergenceHint") }}</p>
      <div class="resource-counts" :aria-label="t('deployments.recordedResourceCounts')"><span><DeploymentIcon name="service" />{{ t("common.services") }} <strong>{{ deployment.resources.services }}</strong></span><span><DeploymentIcon name="network" />{{ t("common.networks") }} <strong>{{ deployment.resources.networks }}</strong></span><span><DeploymentIcon name="secret" />{{ t("common.secrets") }} <strong>{{ deployment.resources.secrets }}</strong></span><span><DeploymentIcon name="config" />{{ t("common.configs") }} <strong>{{ deployment.resources.configs }}</strong></span><span v-if="deployment.resources.volumes"><DeploymentIcon name="volume" />{{ t("deployments.volumes") }} <strong>{{ deployment.resources.volumes }}</strong></span></div>
      <template v-if="deployment.comparison_basis === 'none'">
        <p class="meta">{{ t("deployments.initialSnapshotDescription") }}</p>
        <AppTable v-if="deployment.services?.length">
          <template #head><tr><th>{{ t("common.name") }}</th><th>{{ t("common.image") }}</th><th>{{ t("common.replicas") }}</th></tr></template>
          <tr v-for="service in deployment.services" :key="service.name"><td>{{ service.name }}</td><td>{{ service.image || "—" }}</td><td>{{ service.replicas || "—" }}</td></tr>
        </AppTable>
        <div v-for="group in groups.filter(item => resourceIcon(item.type) !== 'service')" :key="group.type + ':' + group.name" class="attempt-resource">
          <span class="resource-label"><DeploymentIcon :name="resourceIcon(group.type)" /> <span class="meta">{{ resourceLabel(group.type) }}</span> <strong>{{ group.name }}</strong></span>
        </div>
      </template>
      <p v-else-if="!deployment.diff_available" class="meta">{{ t("deployments.changesUnavailableDescription") }}</p>
      <p v-else-if="!groups.length" class="meta">{{ t("deployments.noChanges") }}</p>
      <template v-if="deployment.comparison_basis !== 'none' && deployment.diff_available">
      <template v-for="group in groups" :key="group.type + ':' + group.name">
      <div v-if="group.operation === 'removed'" class="attempt-resource resource-removed">
        <span class="resource-label"><DeploymentIcon :name="resourceIcon(group.type)" /> <span class="meta">{{ resourceLabel(group.type) }}</span> <strong>{{ group.name }}</strong></span>
        <AppStatusBadge variant="neutral">{{ t("deployments.removed") }}</AppStatusBadge>
      </div>
      <details v-else class="attempt-resource" open>
        <summary><span><DeploymentIcon :name="resourceIcon(group.type)" /> <span class="meta">{{ resourceLabel(group.type) }}</span> <strong>{{ group.name }}</strong></span><AppStatusBadge :variant="group.operation === 'added' ? 'success' : group.operation === 'removed' ? 'neutral' : 'info'">{{ t("deployments." + group.operation) }}</AppStatusBadge></summary>
        <div v-for="[section, changes] in changeSections(group.changes)" :key="section" class="attempt-change-section"><h3>{{ t("deployments." + section) }}</h3><div v-for="change in changes" :key="change.field" class="attempt-change"><strong>{{ changeLabel(change.field) }}</strong><div class="change-values"><div v-if="change.operation !== 'added'" class="change-before"><span>−</span><code>{{ displayValue(change.before, change.redacted) }}</code></div><div v-if="change.operation !== 'removed'" class="change-after"><span>+</span><code>{{ displayValue(change.after, change.redacted) }}</code></div></div></div></div>
      </details></template></template>
    </AppPanel>
    <AppPanel v-else id="attempt-v2-configuration-panel" role="tabpanel" aria-labelledby="attempt-v2-configuration-tab" class="detail-section" content-class="attempt-detail-content">
      <div class="attempt-panel-heading"><h2>{{ t("deployments.snapshot") }} <AppInfoPopover id="a2-yaml-info" :label="t('deployments.aboutSnapshot')">{{ t("deployments.maskedHint") }}</AppInfoPopover></h2><AppButton v-if="configuration" variant="secondary" compact @click="copy(configuration, 'yaml')">{{ copied === 'yaml' ? t("common.copied") : t("deployments.copyYaml") }}</AppButton></div>
      <p class="meta">{{ t("deployments.maskedHint") }}</p>
      <p v-if="!configuration" class="meta">{{ t("deployments.snapshotUnavailable") }}</p>
      <div v-else class="attempt-yaml manifest-code"><div class="yaml-lines" aria-hidden="true"><span v-for="n in configuration.trimEnd().split('\n').length" :key="n">{{ n }}</span></div><pre class="shj-lang-yaml" :aria-label="t('deployments.desiredYaml')"><code><span v-for="(token,index) in yamlTokens" :key="index" :class="token.token ? 'shj-syn-' + token.token : undefined">{{ token.text }}</span></code></pre></div>
    </AppPanel>

    <AppDrawer :open="drawer !== null" labelledby="a2-drawer-title" @close="drawer = null">
      <template #title><h2 id="a2-drawer-title">{{ drawer === 'commit' ? t("deploymentMock.sourceCommit") : t("assistant.explainDeploymentError") }}</h2></template>
      <div class="attempt-drawer">
        <template v-if="drawer === 'commit' && mockCommit"><div class="attempt-panel-heading"><strong class="mono">{{ deployment.commit }}</strong><AppCopyButton :value="deployment.commit" :label="t('common.copy')" /></div><p><strong>{{ mockCommit.author }}</strong> · {{ date(mockCommit.at) }} · UTC+3</p><p>{{ mockCommit.message }}</p><p class="meta">{{ t("deploymentMock.sourceVsExecution") }}</p></template>
        <template v-else-if="drawer === 'assistant'"><p class="meta">{{ t("deploymentMock.assistantPreview") }}</p><pre class="attempt-prompt">{{ prompt }}</pre><AppButton variant="secondary" compact @click="copy(prompt, 'prompt')">{{ copied === 'prompt' ? t("common.copied") : t("common.copy") }}</AppButton></template>
      </div>
    </AppDrawer>
    <NodeEventDetailsDrawer
      :open="selectedEvent !== null"
      :event="null"
      :event-id="selectedEvent?.journal_event_id"
      :nodes="eventNodes"
      title-id="deployment-node-event-details-title"
      @close="selectedEvent = null"
    />
  </div>
</template>

<style scoped>
/* Flat two-column dossier: untimed swarm-deploy intent stays separate from
   the continuous timeline of persisted execution facts. */
.attempt-page { display:grid; gap:12px; min-width:0; container:deployment-attempt / inline-size; }
.attempt-header { min-width:0; display:flex; justify-content:space-between; align-items:center; gap:12px; }
.attempt-heading { display:grid; grid-template-columns:auto minmax(0,1fr); align-items:center; gap:12px; }
.attempt-heading-icon { box-sizing:content-box; width:24px; height:24px; padding:10px; border-radius:8px; color:var(--muted); background:var(--surface-muted); }
.attempt-heading-content { min-width:0; }
.attempt-eyebrow { color:var(--muted); font-size:.84rem; }
.attempt-title-row { display:flex; align-items:center; gap:6px 10px; flex-wrap:wrap; }
.attempt-title-row h1 { font-size:clamp(1.3rem,3vw,1.85rem); line-height:1.2; margin:0; overflow-wrap:anywhere; }
.attempt-stack-link { color:var(--text); text-decoration:none; }
.attempt-stack-link:hover { text-decoration:underline; }
.heading-commit { display:inline-flex; align-items:center; gap:5px; }
.heading-commit :deep(.deployment-icon) { color:var(--muted); }
.attempt-page :deep(.app-copy-button) { width:24px; height:24px; flex-shrink:0; }
.mono { font-family:ui-monospace,SFMono-Regular,Consolas,monospace; font-size:.8rem; overflow-wrap:anywhere; }
.attempt-link { color:var(--interactive-primary); border:0; padding:0; background:transparent; font:inherit; cursor:pointer; font-weight:600; }
.attempt-link:hover { text-decoration:underline; transform:none; }
.attempt-arrow { width:12px; height:12px; vertical-align:middle; }
.count { display:inline-block; border-radius:99px; padding:1px 6px; font-size:.75rem; background:var(--surface-muted); color:var(--muted); font-weight:600; }
.attempt-layout { display:grid; grid-template-columns:260px minmax(0,1fr); grid-template-areas:"context timeline"; gap:18px 24px; align-items:start; min-width:0; }
.attempt-layout > * { min-width:0; }
.attempt-main { grid-area:timeline; border-inline-start:1px solid var(--border-subtle); padding-inline-start:24px; border-radius:0; align-self:stretch; overflow:visible; }
.attempt-context { grid-area:context; display:grid; gap:18px; align-content:start; min-width:0; }
.attempt-context-section { min-width:0; }
.attempt-context-section h3 { display:flex; align-items:center; gap:6px; flex-wrap:wrap; }
.attempt-context-id { display:flex; align-items:center; gap:4px; color:var(--muted); margin-top:-4px; }
.metadata-value { display:flex; align-items:center; gap:2px; overflow-wrap:anywhere; }
.attempt-metadata :deep(.app-table--summary tbody th) { width:40%; font-size:.78rem; }
.attempt-metadata :deep(.app-table--summary tbody td) { font-size:.78rem; }
.attempt-metadata :deep(.app-table--summary tbody th), .attempt-metadata :deep(.app-table--summary tbody td) { padding:6px 0; }
.attempt-metadata :deep(.app-table--summary tbody th) { padding-inline-end:8px; }
.attempt-page :deep(.app-panel-header) { padding:0; border:0; }
.attempt-page :deep(.app-panel-header h2) { margin:0; font-size:1rem; }
.attempt-page :deep(.attempt-content), .attempt-page :deep(.attempt-detail-content) { padding:0; min-width:0; }
/* Newest attempt is the first slide. The track is independently scrollable
   and accessible by direct click, arrow buttons or arrow keys. */
.attempt-carousel { display:grid; grid-template-columns:26px minmax(0,1fr) 26px; align-items:stretch; gap:0; margin:7px 0 5px; border-block:1px solid var(--border-subtle); }
.attempt-carousel-track { position:relative; display:flex; min-width:0; gap:0; overflow-x:auto; scroll-snap-type:x mandatory; scrollbar-width:thin; }
.attempt-choice { display:grid; align-content:center; gap:3px; flex:1 0 min(235px,85%); min-width:0; scroll-snap-align:start; padding:6px 10px; background:transparent; border:0; border-inline-end:1px solid var(--border-subtle); border-radius:0; text-align:left; color:var(--text); font:inherit; cursor:pointer; }
.attempt-choice:last-child { border-inline-end:0; }
.attempt-carousel .carousel-arrow { align-self:stretch; width:26px; height:auto; padding:0; border:0; border-radius:0; background:transparent; box-shadow:none; color:var(--muted); }
.attempt-carousel .carousel-newer { border-inline-end:1px solid var(--border-subtle); }
.attempt-carousel .carousel-older { border-inline-start:1px solid var(--border-subtle); }
.attempt-carousel .carousel-arrow:hover:not(:disabled) { background:var(--surface-hover); color:var(--text); transform:none; filter:none; }
.attempt-carousel .carousel-arrow:focus-visible { outline:2px solid var(--accent-focus); outline-offset:-2px; }
.carousel-arrow svg { width:16px; height:16px; }
.carousel-arrow:disabled { opacity:.3; cursor:default; }
.attempt-choice:focus-visible { outline:2px solid var(--accent-focus); outline-offset:-2px; }
.attempt-choice:hover { background:var(--surface-hover); transform:none; }
.attempt-choice.active { background:var(--surface-muted); box-shadow:inset 0 -2px var(--interactive-primary); }
.attempt-choice-top { display:flex; gap:6px; align-items:center; justify-content:space-between; flex-wrap:wrap; }
.attempt-choice strong { font-size:.84rem; }
.attempt-choice .meta { font-size:.75rem; }
.attempt-panel-heading { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:8px; }
.attempt-panel-heading h2 { font-size:1rem; margin:0; display:flex; gap:7px; align-items:center; flex-wrap:wrap; }
.execution-plan { margin:8px 0 14px; padding:10px 12px; border:1px solid var(--border-subtle); border-radius:6px; background:var(--surface-muted); }
.execution-plan-heading { display:flex; align-items:flex-start; justify-content:space-between; gap:12px; }
.execution-plan-heading h3,.execution-facts-heading h3 { margin:0; font-size:.9rem; }
.execution-plan-heading p { margin:2px 0 0; font-size:.76rem; }
.execution-plan-heading .timeline-source::after { content:none; }
.execution-plan-list { display:grid; list-style:none; margin:9px 0 0; padding:0; }
.execution-plan-step { position:relative; display:grid; grid-template-columns:12px minmax(0,1fr) auto; gap:8px; align-items:start; min-height:38px; padding:5px 0; font-size:.84rem; }
.execution-plan-step:not(:last-child)::before { content:""; position:absolute; left:5.5px; top:17px; bottom:-6px; width:1px; background:var(--border-default); }
.execution-plan-marker { z-index:1; width:9px; height:9px; margin-top:5px; border:2px solid var(--interactive-primary); border-radius:50%; background:var(--surface-muted); }
.execution-plan-step > div { display:grid; gap:1px; }
.execution-plan-step small { font-size:.76rem; }
.execution-plan-skipped { margin:6px 0 0 20px; font-size:.76rem; }
.execution-facts-heading { display:flex; align-items:center; gap:7px; margin:0 0 5px; }
.attempt-observation { font-size:.76rem; margin:6px 0 0; line-height:1.4; }
.attempt-diagnostic { border-inline-start:2px solid var(--border-default); background:var(--surface-muted); padding:7px 10px; }
.attempt-diagnostic strong { display:flex; align-items:center; gap:6px; color:var(--text); }
.attempt-diagnostic p { margin:4px 0 2px; color:var(--muted); }
.attempt-diagnostic pre,.attempt-prompt { white-space:pre-wrap; overflow-wrap:anywhere; font-size:.8rem; margin:3px 0 0; }
.attempt-actions { display:flex; gap:6px; flex-wrap:wrap; }
.attempt-page :deep(.app-button--compact) { padding:4px 8px; font-size:.8rem; }
.journal-errors { color:var(--error); font-size:.76rem; font-weight:500; }
.timeline-range { display:flex; align-items:center; gap:5px; margin:2px 0 6px; font-size:.75rem; }
.execution-timeline { list-style:none; padding:0; margin:0; border-top:1px solid var(--border-subtle); }
.timeline-record { --marker:var(--info); position:relative; display:grid; grid-template-columns:66px 12px minmax(220px,315px) minmax(0,1fr) 132px; column-gap:8px; align-items:start; min-height:35px; padding:5px 4px 5px 0; border-bottom:1px solid var(--border-subtle); font-size:.84rem; }
.timeline-record::before { content:""; position:absolute; width:1px; background:var(--border-default); top:0; bottom:0; left:79.5px; }
.timeline-record:first-child::before { top:17px; }
.timeline-record:last-child::before { bottom:auto; height:17px; }
.timeline-record--success { --marker:var(--success); }
.timeline-record--error { --marker:var(--error); }
.timeline-record--warning { --marker:var(--warning); }
.timeline-record--neutral { --marker:var(--muted); }
.timeline-marker { z-index:1; width:8px; height:8px; border-radius:50%; background:var(--marker); justify-self:center; align-self:start; margin-top:8px; }
.timeline-clock { align-self:start; padding-top:4px; color:var(--muted); font-variant-numeric:tabular-nums; white-space:nowrap; }
.timeline-event { display:grid; grid-template-columns:74px minmax(0,1fr); align-items:baseline; gap:6px; min-width:0; }
.timeline-event-detail,.timeline-resource,.timeline-actions { display:flex; flex-wrap:wrap; align-items:center; gap:4px 6px; min-width:0; overflow-wrap:anywhere; }
.timeline-event,.timeline-resource { padding-top:4px; }
.timeline-source { display:flex; align-items:baseline; justify-content:space-between; gap:4px; color:var(--muted); font-size:.76rem; white-space:nowrap; min-width:0; }
.timeline-source > span { min-width:0; overflow:hidden; text-overflow:ellipsis; }
.timeline-action { font-weight:500; }
.timeline-source::after { content:"·"; flex:none; }
.timeline-resource .meta { font-size:.76rem; }
.timeline-actions { justify-content:flex-end; }
.timeline-record :deep(.app-status-badge) { padding-inline:6px; font-size:.76rem; }
.event-reason { color:var(--muted); font-size:.76rem; overflow-wrap:anywhere; }
.log-truncated { font-size:.73rem; color:var(--warning); }
.job-unavailable { font-size:.75rem; }
.timeline-expanded { grid-column:3/-1; margin:4px 0 2px; min-width:0; }
.attempt-log { border-inline-start:2px solid var(--border-default); background:var(--surface-code); padding:0 9px 7px; }
.attempt-log-bar { display:flex; align-items:center; justify-content:space-between; color:var(--muted); }
.attempt-log pre { font-size:.79rem; white-space:pre-wrap; overflow-wrap:anywhere; margin:3px 0; line-height:1.45; }
.attempt-event-open { border:0; border-radius:0; background:transparent; color:var(--text); box-shadow:none; padding:1px 5px; font-size:1rem; }
.attempt-event-open:hover { color:var(--accent-strong); background:var(--surface-muted); transform:none; }
.resource-counts { display:flex; flex-wrap:wrap; gap:14px; padding:8px 0; border-bottom:1px solid var(--border-subtle); }
.resource-counts span { display:flex; gap:6px; align-items:center; color:var(--muted); font-size:.84rem; }
.resource-counts strong { color:var(--text); }
.attempt-resource { margin-top:5px; border-bottom:1px solid var(--border-subtle); padding-bottom:6px; }
.resource-label { display:inline-flex; align-items:center; gap:7px; min-width:0; overflow-wrap:anywhere; }
.resource-removed { display:flex; justify-content:space-between; align-items:center; gap:8px; padding:7px 0; }
.attempt-resource summary { cursor:pointer; display:list-item; padding:7px 0; }
.attempt-resource summary > span:first-child { display:inline-flex; align-items:center; gap:7px; }
.attempt-resource summary > :deep(.app-status-badge) { float:right; }
.attempt-change-section { margin-left:20px; border-top:1px solid var(--border-subtle); padding:6px 0; }
.attempt-change-section h3 { color:var(--muted); font-size:.76rem; margin:0 0 3px; }
.attempt-change { display:grid; grid-template-columns:145px minmax(0,1fr); gap:8px; padding:3px 0; font-size:.84rem; }
.change-values { display:grid; gap:2px; min-width:0; }
.change-before code,.change-after code { white-space:pre-wrap; overflow-wrap:anywhere; min-width:0; }
.change-before,.change-after { display:flex; gap:7px; padding:4px 7px; border-radius:3px; font-size:.8rem; overflow-wrap:anywhere; }
.change-before { background:var(--error-muted); color:var(--error); }
.change-after { background:var(--success-muted); color:var(--success); }
.attempt-yaml { display:flex; border:1px solid var(--border-default); border-radius:6px; background:var(--surface-code); max-height:60vh; overflow:auto; font:.85rem/1.5 ui-monospace,monospace; }
.yaml-lines { display:grid; align-content:start; padding:8px 9px; color:var(--muted); background:var(--surface-muted); user-select:none; text-align:right; }
.attempt-yaml > .yaml-lines { display:grid; min-width:0; }
.attempt-yaml pre { margin:0; padding:8px; font:inherit; white-space:pre; }
.attempt-drawer { padding:16px; min-width:0; }
.attempt-drawer .mono { overflow-wrap:anywhere; }
.attempt-prompt { background:var(--surface-code); padding:10px; margin:10px 0; }
@container deployment-attempt (max-width:1050px) {
  .attempt-layout { gap:18px 16px; grid-template-columns:230px minmax(0,1fr); }
  .attempt-main { padding-inline-start:16px; }
  .timeline-record { grid-template-columns:66px 12px minmax(0,1fr) minmax(0,1fr) 112px; }
}
@container deployment-attempt (max-width:810px) {
  .attempt-layout { grid-template-columns:minmax(0,1fr); grid-template-areas:"timeline" "context"; grid-template-rows:auto auto; gap:18px; }
  .attempt-main { border-inline-start:0; padding-inline-start:0; }
  .attempt-context { grid-template-columns:repeat(2,minmax(0,1fr)); gap:16px; }
  .attempt-change { grid-template-columns:1fr; gap:5px; }
  .attempt-change-section { margin-left:0; }
}
@container deployment-attempt (max-width:600px) {
  .attempt-heading { grid-template-columns:minmax(0,1fr); gap:0; }
  .attempt-heading-icon { display:none; }
  .attempt-title-row { gap:4px 8px; }
  .attempt-choice-top { justify-content:flex-start; }
  .attempt-header { display:block; position:relative; }
  .attempt-choice { flex-basis:85%; padding-inline:7px; }
  .attempt-context { grid-template-columns:minmax(0,1fr); }
  .timeline-record { grid-template-columns:64px 12px minmax(0,1fr) auto; column-gap:6px; row-gap:5px; padding-block:7px; }
  .timeline-record::before { left:75.5px; }
  .timeline-clock { grid-column:1; grid-row:1; }
  .timeline-marker { grid-column:2; grid-row:1; }
  .timeline-event { grid-column:3/-1; grid-row:1; }
  .timeline-resource { grid-column:3; grid-row:2; }
  .timeline-actions { grid-column:4; grid-row:2; }
  .timeline-expanded { grid-row:3; grid-column:3/-1; }
  .timeline-source { font-size:.73rem; }
  .timeline-actions { max-width:110px; }
}
</style>
