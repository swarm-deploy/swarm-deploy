<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter, type LocationQueryRaw, type RouteLocationRaw } from "vue-router";
import { ApiError } from "../api/client";
import { fetchCronJobs, fetchCronRuns, fetchCronLaunchPreview, rerunCronRun, startCronRun, type CronListJobsResult, type CronListRunsParams, type CronStartRunRequest } from "../api/cron";
import { t } from "../i18n";
import AppPagination from "../components/common/AppPagination.vue";
import AppTableEmpty from "../components/common/AppTableEmpty.vue";
import AppTabs from "../components/common/AppTabs.vue";
import PageScaffold from "../components/common/PageScaffold.vue";
import CronErrorNotice from "../components/cron/CronErrorNotice.vue";
import CronJobsTable from "../components/cron/CronJobsTable.vue";
import CronRunDetailsDrawer from "../components/cron/CronRunDetailsDrawer.vue";
import CronRunsFilters from "../components/cron/CronRunsFilters.vue";
import CronRunsTable from "../components/cron/CronRunsTable.vue";
import { cronFiltersError, isServiceVersion, newConfirmationKey } from "../components/cron/cronPresentation";
import "../components/cron/cron.css";

const route = useRoute();
const router = useRouter();
const tab = computed(() => route.name === "cron-runs" || route.name === "cron-run-details" ? "runs" : "jobs");
const runID = computed(() => typeof route.params.runID === "string" ? route.params.runID : "");
const tabs = computed(() => [
  { value: "jobs", label: t("cron.jobs"), id: "cron-jobs-tab", panelId: "cron-jobs-panel" },
  { value: "runs", label: t("cron.runs"), id: "cron-runs-tab", panelId: "cron-runs-panel" },
]);

const jobs = ref<CronListJobsResult>();
const jobsLoading = ref(false);
const jobsError = ref<unknown>();
let jobsRequest = 0;
const jobsByID = computed(() => new Map(jobs.value?.jobs.map((job) => [job.job_id, job])));
const lastReconcile = ref<string>();
const runsRevision = ref(0);
const launching = ref(false);
const launchError = ref<unknown>();
let pendingLaunch: { jobID: string; rerunOf?: string; payload: CronStartRunRequest; key: string } | undefined;

const filterKeys = ["from", "to", "stack_name", "service_name", "job_id", "status", "source", "field_name", "field_type", "field_value"] as const;
const filters = computed<CronListRunsParams>((previous) => {
  const params = readFilters(route.query);
  return previous && JSON.stringify(params) === JSON.stringify(previous) ? previous : params;
});
const filterError = computed(() => cronFiltersError(filters.value));

function readFilters(query: LocationQueryRaw): CronListRunsParams {
  const single = (key: string) => {
    const value = query[key];
    return typeof value === "string" ? value : value === null ? "" : undefined;
  };
  const list = (key: string) => {
    const value = query[key];
    const strings = (Array.isArray(value) ? value : [value]).filter((item): item is string => typeof item === "string" && item !== "");
    return strings.length ? strings : undefined;
  };
  return {
    from: single("from"),
    to: single("to"),
    stack_name: single("stack_name"),
    service_name: single("service_name"),
    job_id: single("job_id"),
    status: list("status"),
    source: list("source"),
    field_name: single("field_name"),
    field_type: single("field_type") as CronListRunsParams["field_type"],
    field_value: single("field_value"),
  };
}

function applyFilters(value: CronListRunsParams) {
  const query: LocationQueryRaw = { ...route.query };
  for (const key of filterKeys) {
    const filter = value[key];
    if (filter?.length || (key === "field_value" && filter === "")) query[key] = filter;
    else delete query[key];
  }
  void router.push({ query, hash: route.hash });
}

function reportReconcile(timestamp?: string) {
  if (timestamp && (!lastReconcile.value || Date.parse(timestamp) > Date.parse(lastReconcile.value))) {
    lastReconcile.value = timestamp;
  }
}

async function loadRuns(query: CronListRunsParams, cursor?: string) {
  const page = await fetchCronRuns({ ...query, cursor });
  reportReconcile(page.last_reconcile_at);
  return { items: page.runs, nextCursor: page.next_cursor, metadata: { gaps: page.schedule_gaps } };
}

async function loadJobs() {
  const request = ++jobsRequest;
  jobsLoading.value = true;
  jobsError.value = undefined;
  try {
    const result = await fetchCronJobs();
    if (request !== jobsRequest) return;
    jobs.value = result;
    reportReconcile(result.last_reconcile_at);
  } catch (error) {
    if (request === jobsRequest) jobsError.value = error;
  } finally {
    if (request === jobsRequest) jobsLoading.value = false;
  }
}

function selectTab(value: string) {
  if (value !== tab.value) void router.push({ name: value === "jobs" ? "cron-jobs" : "cron-runs" });
}

function runLink(id: string, artifacts = false): RouteLocationRaw {
  return { name: "cron-run-details", params: { runID: id }, query: route.query, hash: artifacts ? "#cron-artifacts" : "" };
}

function closeDrawer() {
  void router.replace({ name: "cron-runs", query: route.query });
}

async function openLaunch(jobID: string, rerunOf?: string) {
  if (launching.value) return;
  launching.value = true;
  launchError.value = undefined;
  try {
    if (!pendingLaunch || pendingLaunch.jobID !== jobID || pendingLaunch.rerunOf !== rerunOf) {
      pendingLaunch = undefined;
      const preview = await fetchCronLaunchPreview(jobID, rerunOf);
      if (!preview.can_start) throw new ApiError(t("cron.launchBlocked"), 409, { error_code: "launch_blocked", reason: preview.block_reason, blocking_run_id: preview.blocking_run_id });
      if (!preview.service_id || !isServiceVersion(preview.service_version)) throw new ApiError(t("cron.versionUnavailable"), 409, { error_code: "version_unavailable" });
      pendingLaunch = { jobID, rerunOf, payload: { service_id: preview.service_id, service_version: preview.service_version }, key: newConfirmationKey() };
    }
    const request = pendingLaunch;
    const result = rerunOf ? await rerunCronRun(rerunOf, request.payload, request.key) : await startCronRun(jobID, request.payload, request.key);
    pendingLaunch = undefined;
    launched(result.run_id);
  } catch (error) {
    if (error instanceof ApiError && error.status === 409) pendingLaunch = undefined;
    launchError.value = error;
  } finally {
    launching.value = false;
  }
}

function refreshAll() {
  void loadJobs();
  if (tab.value === "runs") runsRevision.value++;
}

function launched(id: string) {
  runsRevision.value++;
  void loadJobs();
  void router.push(runLink(id));
}

watch(() => route.path, () => { launchError.value = undefined; });
onMounted(loadJobs);
</script>

<template>
  <PageScaffold :title="t('cron.title')">
    <div class="cron-header-row">
      <AppTabs :model-value="tab" :tabs="tabs" :label="t('cron.title')" @update:model-value="selectTab" />
    </div>

    <section v-if="tab === 'jobs'" id="cron-jobs-panel" role="tabpanel" aria-labelledby="cron-jobs-tab" class="cron-content">
      <CronErrorNotice v-if="launchError && !runID" :error="launchError" :last-reconcile="lastReconcile" :run-link="runLink" />
      <AppTableEmpty v-if="jobsLoading" role="status" :message="t('common.loading')" />
      <CronErrorNotice v-else-if="jobsError" :error="jobsError" :retry="loadJobs" :last-reconcile="lastReconcile" :run-link="runLink" />
      <CronJobsTable v-else-if="jobs" :jobs="jobs.jobs" :run-link="runLink" :launching="launching" @launch="openLaunch" />
    </section>

    <section v-else id="cron-runs-panel" role="tabpanel" aria-labelledby="cron-runs-tab" class="cron-content">
      <CronRunsFilters :filters="filters" :jobs="jobs?.jobs ?? []" @apply="applyFilters" />
      <p v-if="filterError" class="cron-notice" role="alert">{{ filterError }}</p>
      <AppPagination v-else :key="runsRevision" :query="filters" :load-page="loadRuns" :label="t('cron.runsPagination')" hide-when-empty>
        <template #default="{ items, loading, error, errorCause, metadata, retry }">
          <AppTableEmpty v-if="loading" role="status" :message="t('common.loading')" />
          <CronErrorNotice v-else-if="error" :error="errorCause" :retry="retry" :last-reconcile="lastReconcile" :run-link="runLink" />
          <CronRunsTable v-else :runs="items" :gaps="metadata?.gaps ?? []" :jobs="jobsByID" @open="router.push(runLink($event))" />
        </template>
      </AppPagination>
    </section>

    <CronRunDetailsDrawer
      v-if="runID" :key="runID" :runID="runID" :jobs="jobsByID" :show-artifacts="route.hash === '#cron-artifacts'"
      :run-link="runLink" :last-reconcile="lastReconcile" :launching="launching" :launch-error="launchError"
      @close="closeDrawer" @launch="openLaunch" @reconciled="reportReconcile" @resolved="refreshAll"
    />
  </PageScaffold>
</template>
