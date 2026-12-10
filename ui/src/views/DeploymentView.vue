<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { fetchDeployment, fetchDeploymentInitJobLogs, fetchDeploymentTimeline } from "../api/overview";
import type { Deployment, DeploymentTimelineResponse } from "../api/types";
import AppButton from "../components/common/AppButton.vue";
import { t } from "../i18n";
import { openNewAssistantChat } from "../router/assistant";
import { useAssistantStore } from "../stores/assistant";
import { useOverviewStore } from "../stores/overview";
import DeploymentPageDetails from "./DeploymentPageDetails.vue";

const route = useRoute();
const router = useRouter();
const overview = useOverviewStore();
const assistant = useAssistantStore();
const deployment = ref<Deployment | null>(null);
const evidence = ref<DeploymentTimelineResponse | null>(null);
const selectedNumber = ref(0);
const error = ref("");
const evidenceError = ref("");
const evidenceLoading = ref(false);
const refreshing = ref(false);
const refreshError = ref("");
let request = 0;
let evidenceRequest = 0;

async function loadEvidence(id: string) {
  const version = ++evidenceRequest;
  evidenceLoading.value = true;
  evidenceError.value = "";
  try {
    const result = await fetchDeploymentTimeline(id);
    if (version === evidenceRequest) evidence.value = result;
  } catch (cause) {
    if (version === evidenceRequest) evidenceError.value = cause instanceof Error ? cause.message : t("deployments.timelineFailed");
  } finally {
    if (version === evidenceRequest) evidenceLoading.value = false;
  }
}

async function load() {
  const id = String(route.params.id ?? "");
  const version = ++request;
  ++evidenceRequest;
  deployment.value = null;
  refreshing.value = false;
  refreshError.value = "";
  evidence.value = null;
  error.value = "";
  evidenceError.value = "";
  void loadEvidence(id);
  try {
    const result = await fetchDeployment(id);
    if (version !== request) return;
    selectedNumber.value = result.attempts.find(attempt => attempt.id === result.latest_attempt_id)?.number
      ?? Math.max(0, ...result.attempts.map(attempt => attempt.number));
    deployment.value = result;
  } catch (cause) {
    if (version === request) error.value = cause instanceof Error ? cause.message : t("deployments.detailsFallback");
  }
}

// Keep the selected attempt and active tab while updating the persisted state.
async function refresh() {
  if (!deployment.value || refreshing.value) return;
  const id = String(route.params.id);
  const version = request;
  refreshing.value = true;
  refreshError.value = "";
  try {
    const current = deployment.value;
    const latest = current.attempts.find(attempt => attempt.id === current.latest_attempt_id)?.number;
    const result = await fetchDeployment(id);
    if (version !== request) return;
    if (selectedNumber.value === latest || !result.attempts.some(attempt => attempt.number === selectedNumber.value)) {
      selectedNumber.value = result.attempts.find(attempt => attempt.id === result.latest_attempt_id)?.number
        ?? Math.max(0, ...result.attempts.map(attempt => attempt.number));
    }
    deployment.value = result;
    await loadEvidence(id);
  } catch (cause) {
    if (version === request) refreshError.value = cause instanceof Error ? cause.message : t("deployments.detailsFallback");
  } finally {
    if (version === request) refreshing.value = false;
  }
}

function loadLogs(attemptID: string, ordinal: number) {
  return fetchDeploymentInitJobLogs(String(route.params.id), attemptID, ordinal);
}

async function explainError(prompt: string) {
  if (!assistant.enabled || assistant.pending) return;
  if (await openNewAssistantChat(router, route.query)) await assistant.sendMessage(prompt);
}

watch(() => route.params.id, load, { immediate: true });
const timer = window.setInterval(() => {
  if (deployment.value?.status === "running" && !document.hidden) void refresh();
}, 15000);
onBeforeUnmount(() => { window.clearInterval(timer); ++request; ++evidenceRequest; });
</script>

<template>
  <DeploymentPageDetails
    v-if="deployment"
    :key="deployment.id"
    v-model:selected-number="selectedNumber"
    :deployment="deployment"
    :evidence="evidence"
    :evidence-loading="evidenceLoading"
    :evidence-error="evidenceError"
    :load-logs="loadLogs"
    :open-commit="() => overview.openCommitDetailsModal(deployment!.commit)"
    :explain-error="explainError"
    :assistant-enabled="assistant.enabled && !assistant.pending"
    :refreshing="refreshing"
    :refresh-error="refreshError"
    @refresh="refresh"
    @retry-evidence="loadEvidence(deployment.id)"
  />
  <section v-else>
    <RouterLink :to="{ name: 'deployments' }" class="service-inline-link">{{ t("deployments.title") }}</RouterLink>
    <p v-if="error" role="alert">{{ t("deployments.detailError", { error }) }} <AppButton @click="load">{{ t("common.retry") }}</AppButton></p>
    <p v-else role="status">{{ t("deployments.loadingDetails") }}</p>
  </section>
</template>
