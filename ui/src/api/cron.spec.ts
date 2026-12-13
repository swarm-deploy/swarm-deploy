import { afterEach, describe, expect, it, vi } from "vitest";
import { apiRequest, apiTextRequest } from "./client";
import {
  fetchCronJobs, fetchCronLaunchPreview, fetchCronRun, fetchCronRunArtifacts, fetchCronRuns, fetchCronTaskLogs,
  rerunCronRun, resolveCronRun, startCronRun,
} from "./cron";

afterEach(() => {
  vi.unstubAllGlobals();
  document.getElementById("swarm-deploy-runtime-config")?.remove();
});

describe("API error responses", () => {
  it.each([
    [404, "cron_disabled"],
    [404, "not_found"],
    [503, "cron_unavailable"],
  ])("exposes the Cron error code for %i %s", async (status, error_code) => {
    const fetch = vi.fn(() => Promise.resolve(Response.json({
      error_message: "", error_code, reason: "previous_active", blocking_run_id: "427",
    }, { status })));
    vi.stubGlobal("fetch", fetch);
    for (const request of [apiRequest, apiTextRequest]) {
      await expect(request("/api/v1/cron/jobs")).rejects.toMatchObject({
        name: "ApiError", status, message: `HTTP ${status}`, code: error_code, reason: "previous_active", blockingRunID: "427",
      });
    }
  });

  it("uses the server message and falls back for non-JSON responses", async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(Response.json({ error_message: "Requires authentication" }, { status: 403 }))
      .mockResolvedValueOnce(new Response("Bad gateway", { status: 502 }));
    vi.stubGlobal("fetch", fetch);
    await expect(apiRequest("/api/test")).rejects.toMatchObject({ message: "Requires authentication", code: undefined });
    await expect(apiRequest("/api/test")).rejects.toMatchObject({ message: "HTTP 502" });
  });
});

describe("Cron API client", () => {
  it("uses the configured base path, encodes identifiers, and sends repeated query parameters and empty data", async () => {
    const runtime = document.createElement("script");
    runtime.id = "swarm-deploy-runtime-config";
    runtime.type = "application/json";
    runtime.textContent = JSON.stringify({ basePath: "/swarm" });
    document.head.append(runtime);
    const fetch = vi.fn((_path: string) => Promise.resolve(Response.json({})));
    vi.stubGlobal("fetch", fetch);

    await fetchCronJobs();
    await fetchCronRuns({ status: ["failed", "missed"], source: ["manual", "rerun"], field_name: "result", field_value: "" });
    await fetchCronRun("4/27");
    await fetchCronRunArtifacts("4/27", { field_name: "result", field_type: "boolean", field_value: "false", cursor: "a+" });
    await fetchCronTaskLogs("4/27", "task/1", 200);
    await fetchCronLaunchPreview("job/1", "4/27");

    expect(fetch.mock.calls.map(([path]) => path)).toEqual([
      "/swarm/api/v1/cron/jobs",
      "/swarm/api/v1/cron/runs?status=failed&status=missed&source=manual&source=rerun&field_name=result&field_value=",
      "/swarm/api/v1/cron/runs/4%2F27",
      "/swarm/api/v1/cron/runs/4%2F27/artifacts?field_name=result&field_type=boolean&field_value=false&cursor=a%2B",
      "/swarm/api/v1/cron/runs/4%2F27/tasks/task%2F1/logs?tail=200",
      "/swarm/api/v1/cron/jobs/job%2F1/preview?rerun_of=4%2F27",
    ]);
  });

  it("sends the mutation headers and enforces the declared success statuses", async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(Response.json({ run_id: "427" }, { status: 202 }))
      .mockResolvedValueOnce(Response.json({ run_id: "428" }, { status: 202 }))
      .mockResolvedValueOnce(Response.json({ run_id: "427" }, { status: 200 }))
      .mockResolvedValueOnce(Response.json({}, { status: 200 }))
      .mockResolvedValueOnce(Response.json({}, { status: 202 }));
    vi.stubGlobal("fetch", fetch);
    const start = { service_id: "service", service_version: 12 };
    const resolution = { service_id: "service", service_removed: true, reason: "Swarm service was removed" };
    await expect(startCronRun("job", start, "start-key")).resolves.toMatchObject({ run_id: "427" });
    await expect(rerunCronRun("427", start, "rerun-key")).resolves.toMatchObject({ run_id: "428" });
    await expect(resolveCronRun("427", resolution, "resolve-key")).resolves.toMatchObject({ run_id: "427" });
    await expect(startCronRun("job", start, "new-key")).rejects.toMatchObject({ status: 200 });
    await expect(fetchCronJobs()).rejects.toMatchObject({ status: 202 });
    expect(fetch.mock.calls.slice(0, 3)).toEqual([
      ["/api/v1/cron/jobs/job/runs", post(start, "start-key")],
      ["/api/v1/cron/runs/427/rerun", post(start, "rerun-key")],
      ["/api/v1/cron/runs/427/resolve", post(resolution, "resolve-key")],
    ]);
  });
});

function post(payload: object, key: string) {
  return {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Swarm-Deploy-Action": "cron",
      "Idempotency-Key": key,
    },
    body: JSON.stringify(payload),
  };
}
