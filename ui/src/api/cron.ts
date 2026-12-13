import { apiRequest } from "./client";

export interface CronRunSummary {
  run_id: string;
  trigger_source: string;
  actor: string;
  status: string;
  reason: string;
  scheduled_at?: string;
  created_at?: string;
  started_at?: string;
  finished_at?: string;
  artifacts: CronArtifact[];
  artifacts_next_cursor: string;
}

export interface CronScheduleGap {
  from?: string;
  to?: string;
  count?: number;
  reason: string;
}

export interface CronListRunsResult {
  runs: CronRunSummary[];
  next_cursor: string;
  schedule_gaps: CronScheduleGap[];
  last_reconcile_at?: string;
}

export interface CronArtifact {
  artifact_id: string;
  observed_at?: string;
  fields: Record<string, string>;
}

export interface CronListArtifactsResult {
  artifacts: CronArtifact[];
  output_fields: string[];
  next_cursor: string;
}

export interface CronListRunsParams {
  service_name: string;
  stack_name?: string;
  cursor?: string;
}

const cronPath = "/api/v1/cron";
const runPath = (runID: string) => `${cronPath}/runs/${encodeURIComponent(runID)}`;

function get<T>(path: string, params = {}) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined) continue;
    query.set(key, String(value));
  }
  return apiRequest<T>(query.size ? `${path}?${query}` : path, undefined, 200);
}

export const fetchCronRuns = (params: CronListRunsParams) => get<CronListRunsResult>(`${cronPath}/runs`, params);

export const fetchCronRunArtifacts = (runID: string, cursor: string) =>
  get<CronListArtifactsResult>(`${runPath(runID)}/artifacts`, { cursor });

export function startCronRun(serviceID: string, idempotencyKey: string) {
  return apiRequest<{ run_id: string }>(`/api/v1/swarm/services/${encodeURIComponent(serviceID)}/cron/runs`, {
    method: "POST",
    headers: { "Idempotency-Key": idempotencyKey },
  }, 202);
}
