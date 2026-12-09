<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

import type { ClusterJournalEvent, DeploymentAttempt } from "../api/types";
import AppButton from "../components/common/AppButton.vue";
import AppDrawer from "../components/common/AppDrawer.vue";
import AppPanel from "../components/common/AppPanel.vue";
import AppStatusBadge from "../components/common/AppStatusBadge.vue";
import AppTable from "../components/common/AppTable.vue";
import AppTabs from "../components/common/AppTabs.vue";
import DeploymentIcon from "../components/overview/DeploymentIcon.vue";
import { t } from "../i18n";
import {
  commit,
  deployment,
  initJobLogs,
  journalEvents,
} from "../mocks/deploymentPage";
import {
  journalEventName,
  journalEventSummary,
  journalSeverityVariant,
} from "../utils/clusterJournal";
import { shortCommitHash } from "../utils/format";

type Variant = "attempt" | "investigation" | "table";
type Drawer = "commit" | "diff" | "configuration" | "event" | null;
type RecordRow = {
  at: string;
  label: string;
  detail: string;
  event?: ClusterJournalEvent;
  problem?: boolean;
};

const route = useRoute();
const router = useRouter();
const activeVariant = computed<Variant>(() => {
  const value = route.query.variant;
  return value === "investigation" || value === "table" ? value : "attempt";
});
const tabs = computed(() => [
  {
    value: "attempt",
    label: t("deploymentMock.variantAttempt"),
    id: "design-attempt-tab",
    panelId: "design-attempt-panel",
  },
  {
    value: "investigation",
    label: t("deploymentMock.variantInvestigation"),
    id: "design-investigation-tab",
    panelId: "design-investigation-panel",
  },
  {
    value: "table",
    label: t("deploymentMock.variantTable"),
    id: "design-table-tab",
    panelId: "design-table-panel",
  },
]);
const selectedNumber = ref(2);
const selectedAttempt = computed<DeploymentAttempt>(
  () =>
    deployment.attempts.find(
      (attempt) => attempt.number === selectedNumber.value,
    )!,
);
const selectedEvent = ref<ClusterJournalEvent | null>(null);
const drawer = ref<Drawer>(null);
const showLogs = ref(true);
const errorOnly = ref(false);
const attemptEvents = computed(() =>
  selectedNumber.value === 2 ? journalEvents : [],
);
const visibleEvents = computed(() =>
  errorOnly.value
    ? attemptEvents.value.filter(
        (event) => event.severity === "error" || event.severity === "critical",
      )
    : attemptEvents.value,
);
const stages = computed(() => [
  {
    label: t("deploymentMock.initStage"),
    status: selectedAttempt.value.init_jobs[0]?.status ?? "skipped",
  },
  {
    label: t("deploymentMock.applyStage"),
    status: selectedAttempt.value.apply_status,
  },
  {
    label: t("deploymentMock.verifyStage"),
    status: selectedAttempt.value.verification_status,
  },
]);
const records = computed<RecordRow[]>(() => {
  const attempt = selectedAttempt.value;
  const job = attempt.init_jobs[0];
  return [
    {
      at: attempt.started_at,
      label: t("deploymentMock.attemptStarted", { number: attempt.number }),
      detail: t("deploymentMock.recordedAttempt"),
    },
    {
      at: job.started_at,
      label: t("deploymentMock.jobStarted", { name: job.job_name }),
      detail: job.service_name,
    },
    {
      at: job.finished_at,
      label:
        job.status === "failed"
          ? t("deploymentMock.jobFailed")
          : t("deploymentMock.jobSucceeded"),
      detail: t("deploymentMock.savedLogs"),
      problem: job.status === "failed",
    },
    ...attemptEvents.value.map((event) => ({
      at: event.occurred_at,
      label: journalEventName(event),
      detail: `${journalEventSummary(event)} · ${event.node_id}`,
      event,
      problem: event.severity === "error",
    })),
    {
      at: attempt.finished_at ?? attempt.started_at,
      label: t("deploymentMock.attemptFinished", { number: attempt.number }),
      detail:
        attempt.status === "failed"
          ? t("deploymentMock.failure")
          : t("deploymentMock.success"),
      problem: attempt.status === "failed",
    },
  ].sort((a, b) => a.at.localeCompare(b.at));
});

function clock(raw: string): string {
  return raw.slice(11, 19);
}
function stageLabel(status: string): string {
  if (status === "succeeded") return t("deploymentMock.success");
  if (status === "failed") return t("deploymentMock.failure");
  if (status === "skipped") return t("deploymentMock.notStarted");
  if (status === "interrupted") return t("deployments.interrupted");
  if (status === "running") return t("deployments.inProgress");
  return t("common.unknown");
}
function stageVariant(status: string): "success" | "error" | "neutral" {
  return status === "succeeded"
    ? "success"
    : status === "failed"
      ? "error"
      : "neutral";
}
function selectVariant(value: string): void {
  if (value !== "attempt" && value !== "investigation" && value !== "table")
    return;
  void router.replace({
    query: { ...route.query, variant: value === "attempt" ? undefined : value },
  });
}
function selectAttempt(number: number): void {
  selectedNumber.value = number;
  showLogs.value = true;
  selectedEvent.value = number === 2 ? journalEvents[2] : null;
}
function openEvent(event: ClusterJournalEvent): void {
  selectedEvent.value = event;
  drawer.value = "event";
}
watch(activeVariant, () => {
  errorOnly.value = false;
});
</script>

<template>
  <section class="deployment-design">
    <div class="design-note">
      <strong>{{ t("deploymentMock.mockLabel") }}</strong> ·
      {{ t("deploymentMock.mockDescription") }}
    </div>
    <nav class="design-breadcrumb" :aria-label="t('deploymentMock.breadcrumb')">
      <RouterLink :to="{ name: 'deployments' }">{{
        t("deployments.title")
      }}</RouterLink
      ><span>/</span>
      <RouterLink
        :to="{ name: 'stack-details', params: { stack: deployment.stack } }"
        >{{ deployment.stack }}</RouterLink
      ><span>/</span>
      <span>{{ t("deploymentMock.detail") }}</span>
    </nav>
    <header class="design-heading">
      <div>
        <div class="design-title">
          <h1>
            {{ t("deploymentMock.heading", { stack: deployment.stack }) }}
          </h1>
          <AppStatusBadge variant="success" dot>{{
            t("deploymentMock.success")
          }}</AppStatusBadge>
        </div>
        <p class="design-subline">
          {{ t("deploymentMock.overallResult") }} ·
          {{
            t("deploymentMock.attemptsCount", {
              count: deployment.attempt_count,
            })
          }}
          · {{ t("deploymentMock.timezone") }}
        </p>
      </div>
      <div class="design-actions">
        <AppButton
          variant="secondary"
          compact
          @click="drawer = 'configuration'"
          >{{ t("deployments.configuration") }}</AppButton
        ><AppButton variant="secondary" compact @click="drawer = 'diff'">{{
          t("deployments.changes")
        }}</AppButton>
      </div>
    </header>

    <AppPanel class="design-source" content-class="design-source-content">
      <DeploymentIcon name="commit" />
      <span class="design-source-label">{{
        t("deploymentMock.sourceCommit")
      }}</span>
      <span class="design-source-summary"
        ><strong>{{ commit.author }} · {{ clock(commit.at) }}</strong
        ><small>{{ commit.message }}</small></span
      >
      <button
        class="design-link design-mono"
        type="button"
        @click="drawer = 'commit'"
      >
        {{ shortCommitHash(deployment.commit) }} ↗
      </button>
    </AppPanel>

    <AppTabs
      :model-value="activeVariant"
      :tabs="tabs"
      :label="t('deploymentMock.variants')"
      density="compact"
      @update:model-value="selectVariant"
    />

    <section
      v-if="activeVariant === 'attempt'"
      id="design-attempt-panel"
      class="design-attempt-layout"
      role="tabpanel"
      aria-labelledby="design-attempt-tab"
    >
      <AppPanel
        class="design-attempt-nav"
        content-class="design-attempt-nav-content"
      >
        <template #header
          ><h2>{{ t("deployments.attempts") }}</h2></template
        >
        <button
          v-for="attempt in [...deployment.attempts].reverse()"
          :key="attempt.id"
          type="button"
          class="design-attempt-choice"
          :class="{ active: selectedNumber === attempt.number }"
          :aria-pressed="selectedNumber === attempt.number"
          @click="selectAttempt(attempt.number)"
        >
          <span class="design-choice-top"
            ><strong>{{
              t("deploymentMock.attemptNumber", { number: attempt.number })
            }}</strong
            ><AppStatusBadge :variant="stageVariant(attempt.status)">{{
              stageLabel(attempt.status)
            }}</AppStatusBadge></span
          >
          <small
            >{{ clock(attempt.started_at) }}–{{
              clock(attempt.finished_at ?? attempt.started_at)
            }}
            · {{ attempt.duration_ms! / 1000 }}
            {{ t("deploymentMock.seconds") }}</small
          >
        </button>
      </AppPanel>
      <AppPanel class="design-main" content-class="design-content">
        <template #header
          ><div class="design-panel-heading">
            <h2>
              {{
                t("deploymentMock.attemptNumber", { number: selectedNumber })
              }}
            </h2>
            <span class="meta"
              >{{ clock(selectedAttempt.started_at) }}–{{
                clock(selectedAttempt.finished_at ?? selectedAttempt.started_at)
              }}</span
            >
          </div></template
        >
        <div class="design-stages">
          <div v-for="stage in stages" :key="stage.label" class="design-stage">
            <span>{{ stage.label }}</span
            ><AppStatusBadge :variant="stageVariant(stage.status)" dot>{{
              stageLabel(stage.status)
            }}</AppStatusBadge>
          </div>
        </div>
        <p v-if="selectedAttempt.diagnostic" class="design-diagnostic">
          {{ selectedAttempt.diagnostic }}
        </p>
        <h3>{{ t("deploymentMock.initJobsAndLogs") }}</h3>
        <div class="design-job">
          <div>
            <strong>{{ selectedAttempt.init_jobs[0].job_name }}</strong> ·
            {{ selectedAttempt.init_jobs[0].service_name
            }}<small
              >{{ clock(selectedAttempt.init_jobs[0].started_at) }}–{{
                clock(selectedAttempt.init_jobs[0].finished_at)
              }}
              <span v-if="selectedAttempt.init_jobs[0].logs_truncated"
                >· {{ t("deploymentMock.logTruncated") }}</span
              ></small
            >
          </div>
          <AppButton
            variant="secondary"
            compact
            :aria-expanded="showLogs"
            @click="showLogs = !showLogs"
            >{{
              showLogs ? t("deployments.hideLogs") : t("deployments.viewLogs")
            }}</AppButton
          >
        </div>
        <pre
          v-if="showLogs"
          class="design-log"
        ><code>{{ initJobLogs[selectedAttempt.id] }}</code></pre>
        <div class="design-section-heading">
          <h3>{{ t("deploymentMock.journalEvents") }}</h3>
          <span class="meta">{{ t("deploymentMock.scopedCorrelation") }}</span>
        </div>
        <AppTable
          v-if="attemptEvents.length"
          :aria-label="t('deploymentMock.journalEvents')"
          class="design-event-table"
          min-width="540px"
        >
          <template #head
            ><tr>
              <th>{{ t("common.started") }}</th>
              <th>{{ t("common.status") }}</th>
              <th>{{ t("cluster.nodeEvents.resource") }}</th>
              <th>{{ t("cluster.nodeEvents.node") }}</th>
              <th></th></tr
          ></template>
          <tr v-for="event in attemptEvents" :key="event.id">
            <td class="design-mono">{{ clock(event.occurred_at) }}</td>
            <td>
              <AppStatusBadge
                :variant="journalSeverityVariant(event.severity)"
                >{{ journalEventName(event) }}</AppStatusBadge
              >
            </td>
            <td>{{ event.task_id || event.service_name }}</td>
            <td>{{ event.node_id }}</td>
            <td>
              <button
                class="design-link"
                type="button"
                :aria-label="t('deploymentMock.openEvent')"
                @click="openEvent(event)"
              >
                ↗
              </button>
            </td>
          </tr>
        </AppTable>
        <p v-else class="meta">{{ t("deploymentMock.noAttemptEvents") }}</p>
        <p class="design-caveat">{{ t("deploymentMock.correlationCaveat") }}</p>
      </AppPanel>
    </section>

    <section
      v-else-if="activeVariant === 'investigation'"
      id="design-investigation-panel"
      class="design-investigation-layout"
      role="tabpanel"
      aria-labelledby="design-investigation-tab"
    >
      <AppPanel content-class="design-attempt-nav-content"
        ><template #header
          ><h2>{{ t("deployments.attempts") }}</h2></template
        ><button
          v-for="attempt in [...deployment.attempts].reverse()"
          :key="attempt.id"
          type="button"
          class="design-attempt-choice"
          :class="{ active: selectedNumber === attempt.number }"
          @click="selectAttempt(attempt.number)"
        >
          <span class="design-choice-top"
            ><strong>{{
              t("deploymentMock.attemptNumber", { number: attempt.number })
            }}</strong
            ><AppStatusBadge :variant="stageVariant(attempt.status)">{{
              stageLabel(attempt.status)
            }}</AppStatusBadge></span
          ><small
            >{{ clock(attempt.started_at) }}–{{
              clock(attempt.finished_at ?? attempt.started_at)
            }}</small
          >
        </button></AppPanel
      >
      <AppPanel content-class="design-content"
        ><template #header
          ><h2>
            {{ t("deploymentMock.execution", { number: selectedNumber }) }}
          </h2></template
        >
        <ol class="design-timeline">
          <li
            v-for="(row, index) in records"
            :key="`${row.at}-${index}`"
            :class="{ problem: row.problem }"
          >
            <time :datetime="row.at">{{ clock(row.at) }}</time>
            <div>
              <button
                v-if="row.event"
                class="design-link"
                type="button"
                @click="openEvent(row.event)"
              >
                {{ row.label }}</button
              ><strong v-else>{{ row.label }}</strong
              ><small>{{ row.detail }}</small>
            </div>
          </li>
        </ol>
        <p class="design-caveat">
          {{ t("deploymentMock.noInventedStageTimes") }}
        </p>
      </AppPanel>
      <AppPanel class="design-evidence" content-class="design-content"
        ><template #header
          ><h2>{{ t("deploymentMock.evidence") }}</h2></template
        >
        <div class="design-stages compact">
          <div v-for="stage in stages" :key="stage.label" class="design-stage">
            <span>{{ stage.label }}</span
            ><AppStatusBadge :variant="stageVariant(stage.status)">{{
              stageLabel(stage.status)
            }}</AppStatusBadge>
          </div>
        </div>
        <h3>{{ t("deploymentMock.initJobsAndLogs") }}</h3>
        <div class="design-job">
          <strong>{{ selectedAttempt.init_jobs[0].job_name }}</strong
          ><AppButton
            variant="secondary"
            compact
            @click="showLogs = !showLogs"
            >{{
              showLogs ? t("deployments.hideLogs") : t("deployments.viewLogs")
            }}</AppButton
          >
        </div>
        <pre
          v-if="showLogs"
          class="design-log"
        ><code>{{ initJobLogs[selectedAttempt.id] }}</code></pre>
        <h3>{{ t("deploymentMock.journalEvents") }}</h3>
        <template v-if="attemptEvents.length"
          ><button
            v-for="event in attemptEvents"
            :key="event.id"
            type="button"
            class="design-evidence-row"
            :class="{ active: selectedEvent?.id === event.id }"
            @click="selectedEvent = event"
          >
            <span
              >{{ clock(event.occurred_at) }} ·
              {{ journalEventName(event) }}</span
            ><small>{{ event.node_id }}</small></button
          ><button
            v-if="selectedEvent"
            type="button"
            class="design-link design-event-link"
            @click="openEvent(selectedEvent)"
          >
            {{ t("deploymentMock.eventDetails") }} ↗
          </button></template
        >
        <p v-else class="meta">
          {{ t("deploymentMock.noAttemptEvents") }}
        </p></AppPanel
      >
    </section>

    <section
      v-else
      id="design-table-panel"
      class="design-table-layout"
      role="tabpanel"
      aria-labelledby="design-table-tab"
    >
      <div class="design-table-main">
        <AppPanel content-class="design-table-content"
          ><template #header
            ><h2>{{ t("deploymentMock.allAttempts") }}</h2></template
          ><AppTable
            :aria-label="t('deploymentMock.allAttempts')"
            min-width="640px"
            ><template #head
              ><tr>
                <th>{{ t("deployments.attempts") }}</th>
                <th>{{ t("common.started") }}</th>
                <th>{{ t("deploymentMock.initStage") }}</th>
                <th>{{ t("deploymentMock.applyStage") }}</th>
                <th>{{ t("deploymentMock.verifyStage") }}</th>
                <th>{{ t("common.status") }}</th>
                <th></th></tr
            ></template>
            <tr
              v-for="attempt in [...deployment.attempts].reverse()"
              :key="attempt.id"
              :class="{
                'design-selected-row': selectedNumber === attempt.number,
              }"
            >
              <td>
                <button
                  type="button"
                  class="design-link"
                  @click="selectAttempt(attempt.number)"
                >
                  {{
                    t("deploymentMock.attemptNumber", {
                      number: attempt.number,
                    })
                  }}
                </button>
              </td>
              <td class="design-mono">{{ clock(attempt.started_at) }}</td>
              <td>{{ stageLabel(attempt.init_jobs[0].status) }}</td>
              <td>{{ stageLabel(attempt.apply_status) }}</td>
              <td>{{ stageLabel(attempt.verification_status) }}</td>
              <td>
                <AppStatusBadge :variant="stageVariant(attempt.status)">{{
                  stageLabel(attempt.status)
                }}</AppStatusBadge>
              </td>
              <td>
                <button
                  class="design-link"
                  type="button"
                  @click="selectAttempt(attempt.number)"
                >
                  {{ t("deploymentMock.details") }}
                </button>
              </td>
            </tr></AppTable
          ></AppPanel
        >
        <AppPanel content-class="design-table-content"
          ><template #header
            ><div class="design-panel-heading">
              <h2>
                {{ t("deploymentMock.journalEvents") }} ·
                {{
                  t("deploymentMock.attemptNumber", { number: selectedNumber })
                }}
              </h2>
              <label class="design-filter"
                ><input v-model="errorOnly" type="checkbox" />{{
                  t("deploymentMock.errorsOnly")
                }}</label
              >
            </div></template
          ><AppTable
            v-if="visibleEvents.length"
            :aria-label="t('deploymentMock.journalEvents')"
            min-width="530px"
            ><template #head
              ><tr>
                <th>{{ t("common.started") }}</th>
                <th>{{ t("cluster.nodeEvents.action") }}</th>
                <th>{{ t("cluster.nodeEvents.resource") }}</th>
                <th>{{ t("cluster.nodeEvents.node") }}</th>
                <th></th></tr
            ></template>
            <tr v-for="event in visibleEvents" :key="event.id">
              <td class="design-mono">{{ clock(event.occurred_at) }}</td>
              <td>
                <AppStatusBadge
                  :variant="journalSeverityVariant(event.severity)"
                  >{{ journalEventName(event) }}</AppStatusBadge
                >
              </td>
              <td>{{ event.task_id || event.service_name }}</td>
              <td>{{ event.node_id }}</td>
              <td>
                <button
                  class="design-link"
                  type="button"
                  :aria-label="t('deploymentMock.openEvent')"
                  @click="openEvent(event)"
                >
                  ↗
                </button>
              </td>
            </tr></AppTable
          >
          <p v-else class="design-empty meta">
            {{ t("deploymentMock.noAttemptEvents") }}
          </p>
          <p class="design-caveat">
            {{ t("deploymentMock.correlationCaveat") }}
          </p></AppPanel
        >
        <AppPanel content-class="design-table-content"
          ><template #header
            ><div class="design-panel-heading">
              <h2>{{ t("deployments.changes") }}</h2>
              <button
                class="design-link"
                type="button"
                @click="drawer = 'diff'"
              >
                {{ t("deploymentMock.details") }} ↗
              </button>
            </div></template
          ><AppTable :aria-label="t('deployments.changes')" min-width="530px"
            ><template #head
              ><tr>
                <th>{{ t("common.service") }}</th>
                <th>{{ t("deploymentMock.field") }}</th>
                <th>{{ t("deploymentMock.before") }}</th>
                <th>{{ t("deploymentMock.after") }}</th>
              </tr></template
            >
            <tr
              v-for="change in deployment.changes"
              :key="`${change.resourceName}:${change.field}`"
            >
              <td>{{ change.resourceName }}</td>
              <td>{{ change.field }}</td>
              <td class="design-mono">{{ change.before }}</td>
              <td class="design-mono">{{ change.after }}</td>
            </tr></AppTable
          ></AppPanel
        >
      </div>
      <AppPanel class="design-side" content-class="design-content"
        ><template #header
          ><h2>
            {{ t("deploymentMock.attemptNumber", { number: selectedNumber }) }}
          </h2></template
        >
        <div class="design-stages compact">
          <div v-for="stage in stages" :key="stage.label" class="design-stage">
            <span>{{ stage.label }}</span
            ><AppStatusBadge :variant="stageVariant(stage.status)">{{
              stageLabel(stage.status)
            }}</AppStatusBadge>
          </div>
        </div>
        <p v-if="selectedAttempt.diagnostic" class="design-diagnostic">
          {{ selectedAttempt.diagnostic }}
        </p>
        <h3>{{ t("deploymentMock.initJobsAndLogs") }}</h3>
        <div class="design-job">
          <strong>{{ selectedAttempt.init_jobs[0].job_name }}</strong
          ><AppButton
            variant="secondary"
            compact
            @click="showLogs = !showLogs"
            >{{
              showLogs ? t("deployments.hideLogs") : t("deployments.viewLogs")
            }}</AppButton
          >
        </div>
        <pre
          v-if="showLogs"
          class="design-log"
        ><code>{{ initJobLogs[selectedAttempt.id] }}</code></pre>
        <h3>{{ t("deploymentMock.sourceCommit") }}</h3>
        <button type="button" class="design-link" @click="drawer = 'commit'">
          {{ shortCommitHash(deployment.commit) }} ↗
        </button></AppPanel
      >
    </section>

    <AppDrawer
      :open="drawer !== null"
      labelledby="design-drawer-title"
      @close="drawer = null"
    >
      <template #title
        ><h2 id="design-drawer-title">
          {{
            drawer === "commit"
              ? t("deploymentMock.sourceCommit")
              : drawer === "diff"
                ? t("deployments.changes")
                : drawer === "event"
                  ? t("deploymentMock.eventDetails")
                  : t("deployments.configuration")
          }}
        </h2></template
      >
      <div class="design-drawer-body">
        <template v-if="drawer === 'commit'"
          ><p class="design-mono">{{ deployment.commit }}</p>
          <p>{{ commit.author }} · {{ clock(commit.at) }}</p>
          <p>{{ commit.message }}</p>
          <p class="meta">
            {{ t("deploymentMock.sourceVsExecution") }}
          </p></template
        >
        <template v-else-if="drawer === 'diff'"
          ><p class="meta">{{ t("deployments.basisSuccessful") }}</p>
          <AppTable :aria-label="t('deployments.changes')"
            ><tr
              v-for="change in deployment.changes"
              :key="`${change.resourceName}:${change.field}`"
            >
              <th scope="row">
                {{ change.resourceName }} · {{ change.field }}
              </th>
              <td>{{ change.before }} → {{ change.after }}</td>
            </tr></AppTable
          ></template
        >
        <template v-else-if="drawer === 'event' && selectedEvent"
          ><AppTable :aria-label="t('deploymentMock.eventDetails')"
            ><tr>
              <th scope="row">{{ t("cluster.nodeEvents.occurredAt") }}</th>
              <td>{{ selectedEvent.occurred_at }}</td>
            </tr>
            <tr>
              <th scope="row">{{ t("cluster.nodeEvents.receivedAt") }}</th>
              <td>{{ selectedEvent.received_at }}</td>
            </tr>
            <tr>
              <th scope="row">{{ t("cluster.nodeEvents.action") }}</th>
              <td>{{ journalEventName(selectedEvent) }}</td>
            </tr>
            <tr>
              <th scope="row">{{ t("cluster.nodeEvents.node") }}</th>
              <td>{{ selectedEvent.node_id }}</td>
            </tr>
            <tr>
              <th scope="row">{{ t("cluster.nodeEvents.eventId") }}</th>
              <td class="design-mono">{{ selectedEvent.id }}</td>
            </tr></AppTable
          >
          <p class="design-caveat">
            {{ t("deploymentMock.correlationCaveat") }}
          </p></template
        >
        <template v-else
          ><p class="meta">{{ t("deployments.maskedHint") }}</p>
          <pre
            class="design-log"
          ><code>{{ deployment.configuration_yaml }}</code></pre>
        </template>
      </div>
    </AppDrawer>
  </section>
</template>

<style scoped>
.deployment-design {
  display: grid;
  gap: 14px;
  min-width: 0;
}
.design-note {
  font-size: 0.8rem;
  color: var(--muted);
  border: 1px solid var(--accent-border);
  background: var(--accent-muted);
  border-radius: 8px;
  padding: 8px 12px;
}
.design-note strong {
  color: var(--text);
}
.design-breadcrumb {
  display: flex;
  gap: 9px;
  font-size: 0.81rem;
  color: var(--muted);
}
.design-heading {
  display: flex;
  align-items: start;
  justify-content: space-between;
  gap: 18px;
}
.design-heading h1 {
  font-size: 1.55rem;
  line-height: 1.3;
  margin: 0;
}
.design-title {
  display: flex;
  gap: 12px;
  align-items: center;
  flex-wrap: wrap;
}
.design-subline {
  color: var(--muted);
  font-size: 0.83rem;
  margin: 5px 0 0;
}
.design-actions {
  display: flex;
  gap: 8px;
}
.design-source-content {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 11px 15px !important;
}
.design-source :deep(.deployment-icon) {
  color: var(--muted);
}
.design-source-label {
  color: var(--muted);
  font-size: 0.8rem;
}
.design-source-summary {
  flex: 1;
  min-width: 0;
  display: grid;
  gap: 1px;
}
.design-source-summary small {
  color: var(--muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.design-link {
  background: none;
  border: 0;
  color: var(--accent-strong);
  padding: 0;
  text-align: left;
  cursor: pointer;
}
.design-link:hover {
  text-decoration: underline;
  transform: none;
}
.design-link:focus-visible,
.design-attempt-choice:focus-visible,
.design-evidence-row:focus-visible {
  outline: 2px solid var(--accent-focus);
  outline-offset: 2px;
}
.design-mono {
  font:
    0.85rem ui-monospace,
    SFMono-Regular,
    Consolas,
    monospace;
}
.design-attempt-layout {
  display: grid;
  grid-template-columns: 235px minmax(0, 1fr);
  gap: 13px;
  align-items: start;
}
.design-attempt-nav-content {
  padding: 0 !important;
}
.design-attempt-choice {
  display: grid;
  gap: 5px;
  width: 100%;
  padding: 12px 14px;
  text-align: left;
  background: transparent;
  color: var(--text);
  border: 0;
  border-bottom: 1px solid var(--line);
  border-radius: 0;
}
.design-attempt-choice:last-child {
  border-bottom: 0;
}
.design-attempt-choice:hover {
  background: var(--surface-hover);
  transform: none;
}
.design-attempt-choice.active {
  background: var(--surface-selected);
  box-shadow: inset 3px 0 var(--accent-strong);
}
.design-choice-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 5px;
}
.design-attempt-choice small {
  font-size: 0.75rem;
  color: var(--muted);
}
.design-content {
  padding: 15px !important;
}
.design-content h3 {
  margin: 17px 0 8px;
  font-size: 0.85rem;
}
.design-panel-heading,
.design-section-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.design-panel-heading h2,
.design-section-heading h3 {
  margin: 0;
}
.design-stages {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 7px;
}
.design-stage {
  display: grid;
  gap: 5px;
  padding: 9px 10px;
  border: 1px solid var(--border-subtle);
  border-radius: 7px;
  font-size: 0.79rem;
}
.design-stage :deep(.app-status-badge) {
  justify-self: start;
}
.design-diagnostic {
  padding: 9px 11px;
  background: var(--error-muted);
  border-left: 3px solid var(--error);
  font-size: 0.83rem;
  overflow-wrap: anywhere;
}
.design-job {
  border: 1px solid var(--line);
  border-radius: 7px;
  padding: 9px 11px;
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  font-size: 0.83rem;
}
.design-job small {
  display: block;
  color: var(--muted);
}
.design-log {
  background: var(--surface-code);
  border: 1px solid var(--border-default);
  border-radius: 7px;
  padding: 11px;
  white-space: pre-wrap;
  overflow: auto;
  line-height: 1.55;
  font-size: 0.77rem;
  margin: 9px 0 0;
}
.design-section-heading {
  margin-top: 19px;
  margin-bottom: 8px;
}
.design-event-table :deep(.app-table-wrap),
.design-event-table :deep(.app-table) {
  width: 100%;
}
.design-caveat {
  font-size: 0.75rem;
  color: var(--muted);
  margin: 10px 0 0;
}
.design-investigation-layout {
  display: grid;
  grid-template-columns: 200px minmax(0, 1fr) 315px;
  gap: 13px;
  align-items: start;
  min-width: 0;
}
.design-investigation-layout > * {
  min-width: 0;
}
.design-timeline {
  padding: 0;
  margin: 0;
  list-style: none;
}
.design-timeline li {
  display: grid;
  grid-template-columns: 77px minmax(0, 1fr);
  gap: 9px;
  border-left: 1px solid var(--line);
  padding: 2px 0 14px 12px;
  margin-left: 4px;
  position: relative;
  font-size: 0.83rem;
}
.design-timeline li:before {
  content: "";
  position: absolute;
  left: -4px;
  top: 7px;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--info);
}
.design-timeline li.problem:before {
  background: var(--error);
}
.design-timeline time {
  color: var(--muted);
  font-family: ui-monospace, monospace;
  font-size: 0.77rem;
}
.design-timeline small {
  display: block;
  color: var(--muted);
  margin-top: 3px;
}
.design-stages.compact {
  grid-template-columns: 1fr;
}
.design-stages.compact .design-stage {
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.design-evidence-row {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  width: 100%;
  background: transparent;
  color: var(--text);
  border: 0;
  border-bottom: 1px solid var(--line);
  border-radius: 0;
  padding: 8px 0;
  text-align: left;
  font-size: 0.78rem;
}
.design-evidence-row.active {
  color: var(--accent-strong);
}
.design-evidence-row small {
  color: var(--muted);
}
.design-event-link {
  margin-top: 11px;
}
.design-table-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 315px;
  gap: 13px;
  align-items: start;
}
.design-table-main {
  display: grid;
  gap: 13px;
  min-width: 0;
}
.design-table-content {
  padding: 0 !important;
}
.design-table-content :deep(.app-table-wrap) {
  border: 0;
}
.design-table-content :deep(.app-table th),
.design-table-content :deep(.app-table td) {
  font-size: 0.79rem;
}
.design-selected-row {
  background: var(--surface-selected);
}
.design-filter {
  display: flex;
  gap: 5px;
  align-items: center;
  font-size: 0.76rem;
  color: var(--muted);
  white-space: nowrap;
}
.design-empty {
  padding: 14px;
}
.design-table-content > .design-caveat {
  padding: 0 12px 11px;
}
.design-drawer-body {
  padding: 16px;
  min-width: 0;
}
.design-drawer-body :deep(.app-table) {
  word-break: break-word;
}
.design-drawer-body .design-mono {
  overflow-wrap: anywhere;
}
@media (max-width: 1300px) {
  .design-investigation-layout {
    grid-template-columns: 200px minmax(0, 1fr);
  }
  .design-evidence {
    grid-column: 2;
  }
  .design-table-layout {
    grid-template-columns: minmax(0, 1fr) 265px;
  }
}
@media (max-width: 820px) {
  .design-attempt-layout,
  .design-investigation-layout,
  .design-table-layout {
    grid-template-columns: 1fr;
  }
  .design-evidence {
    grid-column: auto;
  }
  .design-attempt-nav-content {
    display: flex;
  }
  .design-attempt-choice {
    border-bottom: 0;
    border-right: 1px solid var(--line);
  }
  .design-heading {
    display: block;
  }
  .design-actions {
    margin-top: 12px;
  }
  .design-source-content {
    flex-wrap: wrap;
  }
  .design-source-summary {
    min-width: 190px;
  }
}
@media (max-width: 520px) {
  .design-stages {
    grid-template-columns: 1fr;
  }
  .design-stage {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .design-source-label {
    display: none;
  }
  .design-heading h1 {
    font-size: 1.27rem;
  }
  .design-job {
    flex-wrap: wrap;
  }
  .design-content {
    padding: 11px !important;
  }
  .design-source-content {
    padding: 10px !important;
  }
}
</style>

<style scoped>
.deployment-design :deep(.app-panel-header) {
  padding: 10px 14px;
  border-bottom: 1px solid var(--border-subtle);
}
.deployment-design :deep(.app-panel-header h2) {
  margin: 0;
  font-size: 0.9rem;
}
.deployment-design :deep(.design-source-content) {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 11px 15px;
}
.deployment-design :deep(.design-attempt-nav-content) {
  padding: 0;
}
.deployment-design :deep(.design-content) {
  padding: 15px;
}
.deployment-design :deep(.design-table-content) {
  padding: 0;
}
@media (max-width: 820px) {
  .deployment-design :deep(.design-attempt-nav-content) {
    display: flex;
  }
}
@media (max-width: 520px) {
  .deployment-design :deep(.design-content) {
    padding: 11px;
  }
  .deployment-design :deep(.design-source-content) {
    padding: 10px;
  }
}
</style>
