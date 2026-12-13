import { apiRequest } from "./client";

export interface CronSpecSummary {
  service_id: string;
  service_version: number;
  image: string;
  image_digest: string;
  mode: string;
  replicas?: number;
  restart_policy_condition: string;
  update_failure_action: string;
  schedule: string;
  effective_tz: string;
  rules_source: string;
  output_fields: string[];
  env_count: number;
  args_count: number;
  mounts_count: number;
  secrets_count: number;
  configs_count: number;
}

export interface CronRun {
  run_id: string;
  job_id: string;
  service_id: string;
  spec_summary?: CronSpecSummary;
  schedule_expr: string;
  effective_tz: string;
  trigger_source: string;
  actor: string;
  rerun_of: string;
  stage: string;
  status: string;
  reason: string;
  holds_slot: boolean;
  blocking_run_id: string;
  collection_status: string;
  collection_reason: string;
  scheduled_at?: string;
  started_at?: string;
  finished_at?: string;
  created_at?: string;
  updated_at?: string;
}

export interface CronJob {
  job_id: string;
  service_name: string;
  stack_name: string;
  current_service_id: string;
  service_exists: boolean;
  active: boolean;
  schedule_expr: string;
  effective_tz: string;
  next_due_at?: string;
  next_due_times: string[];
  spec_error: string;
  mapping_error: string;
  blocked: boolean;
  block_reason: string;
  blocking_run_id: string;
  last_run?: CronRun;
  last_success_run?: CronRun;
  observed_version?: number;
  last_reconcile_at?: string;
}

export interface CronListJobsResult {
  jobs: CronJob[];
  last_reconcile_at?: string;
}

export interface CronScheduleGap {
  job_id: string;
  from?: string;
  to?: string;
  count?: number;
  reason: string;
}

export interface CronCoverage {
  incomplete_observations: number;
  unmapped_jobs: number;
  pending_collections: number;
  last_incomplete_at?: string;
}

export interface CronListRunsResult {
  runs: CronRun[];
  next_cursor: string;
  schedule_gaps: CronScheduleGap[];
  coverage?: CronCoverage;
  last_reconcile_at?: string;
}

export interface CronRulesSnapshot {
  source: string;
  output_fields: string[];
}

export interface CronRunTask {
  task_id: string;
  run_id: string;
  slot: number;
  desired_state: string;
  state: string;
  node_id: string;
  node_os: string;
  node_arch: string;
  image: string;
  image_digest: string;
  exit_code?: number;
  error_message: string;
  created_at?: string;
  started_at?: string;
  finished_at?: string;
  rules?: CronRulesSnapshot;
  collection_status: string;
  collection_reason: string;
  collection_attempts: number;
  next_attempt_at?: string;
  collection_deadline?: string;
  tty: boolean;
}

export interface CronArtifactValue {
  type: string;
  value: string;
}

export interface CronArtifact {
  artifact_id: string;
  run_id: string;
  task_id: string;
  stream: string;
  observed_at?: string;
  fields: Record<string, CronArtifactValue>;
  sanitized_source: string;
}

export interface CronListArtifactsResult {
  artifacts: CronArtifact[];
  output_fields: string[];
  next_cursor: string;
}

export interface CronRunDetails {
  run?: CronRun;
  tasks: CronRunTask[];
  reruns: CronRun[];
  original_run?: CronRun;
  artifacts: CronArtifact[];
  artifacts_next_cursor: string;
  can_resolve: boolean;
  resolve_block_reason: string;
  current_service_id: string;
  current_service_version?: number;
  service_removed: boolean;
  slot_held: boolean;
  last_reconcile_at?: string;
}

export interface CronLogLine {
  timestamp?: string;
  stream: string;
  text: string;
}

export interface CronTaskLogs {
  availability: string;
  reason: string;
  truncated: boolean;
  lines: CronLogLine[];
}

export interface CronVisibleChange {
  original_json: string;
  current_json: string;
}

export interface CronLaunchPreview {
  job_id: string;
  rerun_of: string;
  service_id: string;
  service_version?: number;
  original?: CronSpecSummary;
  original_unavailable_reason: string;
  current?: CronSpecSummary;
  changed_fields: Record<string, CronVisibleChange>;
  comparison_scope: string;
  next_due_at?: string;
  can_start: boolean;
  block_reason: string;
  blocking_run_id: string;
}

export interface CronStartRunRequest {
  service_id: string;
  service_version: number;
}

export interface CronResolveRunRequest {
  service_id: string;
  service_version?: number;
  service_removed: boolean;
  reason: string;
}

export interface CronFieldFilter {
  field_name?: string;
  field_type?: "" | "string" | "number" | "boolean";
  field_value?: string;
}

export interface CronListArtifactsParams extends CronFieldFilter {
  page_size?: number;
  cursor?: string;
}

export interface CronListRunsParams extends CronListArtifactsParams {
  job_id?: string;
  stack_name?: string;
  service_name?: string;
  status?: string[];
  source?: string[];
  from?: string;
  to?: string;
}

const cronPath = "/api/v1/cron";
const jobPath = (jobID: string) => `${cronPath}/jobs/${encodeURIComponent(jobID)}`;
const runPath = (runID: string) => `${cronPath}/runs/${encodeURIComponent(runID)}`;

function get<T>(path: string, params = {}) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined) continue;
    for (const item of Array.isArray(value) ? value : [value]) query.append(key, String(item));
  }
  return apiRequest<T>(query.size ? `${path}?${query}` : path, undefined, 200);
}

function post(
  path: string, payload: CronStartRunRequest | CronResolveRunRequest, idempotencyKey: string, status: 200 | 202,
) {
  return apiRequest<CronRun>(path, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Swarm-Deploy-Action": "cron",
      "Idempotency-Key": idempotencyKey,
    },
    body: JSON.stringify(payload),
  }, status);
}

export const fetchCronJobs = () => get<CronListJobsResult>(`${cronPath}/jobs`);
export const fetchCronRuns = (params: CronListRunsParams = {}) => get<CronListRunsResult>(`${cronPath}/runs`, params);
export const fetchCronRun = (runID: string) => get<CronRunDetails>(runPath(runID));
export const fetchCronRunArtifacts = (runID: string, params: CronListArtifactsParams = {}) =>
  get<CronListArtifactsResult>(`${runPath(runID)}/artifacts`, params);
export const fetchCronTaskLogs = (runID: string, taskID: string, tail?: number) =>
  get<CronTaskLogs>(`${runPath(runID)}/tasks/${encodeURIComponent(taskID)}/logs`, { tail });
export const fetchCronLaunchPreview = (jobID: string, rerunOf?: string) =>
  get<CronLaunchPreview>(`${jobPath(jobID)}/preview`, { rerun_of: rerunOf });
export const startCronRun = (jobID: string, payload: CronStartRunRequest, idempotencyKey: string) =>
  post(`${jobPath(jobID)}/runs`, payload, idempotencyKey, 202);
export const rerunCronRun = (runID: string, payload: CronStartRunRequest, idempotencyKey: string) =>
  post(`${runPath(runID)}/rerun`, payload, idempotencyKey, 202);
export const resolveCronRun = (runID: string, payload: CronResolveRunRequest, idempotencyKey: string) =>
  post(`${runPath(runID)}/resolve`, payload, idempotencyKey, 200);
