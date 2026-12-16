import { afterEach, describe, expect, it, vi } from "vitest";
import { apiRequest, apiTextRequest } from "./client";
import { fetchCronRunArtifacts, fetchCronRuns, startCronRun } from "./cron";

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
      await expect(request("/api/v1/cron/runs?service_name=ops_backup")).rejects.toMatchObject({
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
  it("encodes the selected service, run ID and opaque paging cursors", async () => {
    const runtime = document.createElement("script");
    runtime.id = "swarm-deploy-runtime-config";
    runtime.type = "application/json";
    runtime.textContent = JSON.stringify({ basePath: "/swarm" });
    document.head.append(runtime);
    const fetch = vi.fn((_path: string) => Promise.resolve(Response.json({})));
    vi.stubGlobal("fetch", fetch);

    await fetchCronRuns({ service_name: "ops_backup", stack_name: "ops", cursor: "a+" });
    await fetchCronRunArtifacts("4/27", "b+c");

    expect(fetch.mock.calls.map(([path]) => path)).toEqual([
      "/swarm/api/v1/cron/runs?service_name=ops_backup&stack_name=ops&cursor=a%2B",
      "/swarm/api/v1/cron/runs/4%2F27/artifacts?cursor=b%2Bc",
    ]);
  });

  it("sends the mutation headers and enforces the declared success statuses", async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(Response.json({ run_id: "427" }, { status: 202 }))
      .mockResolvedValueOnce(Response.json({}, { status: 200 }))
      .mockResolvedValueOnce(Response.json({}, { status: 202 }));
    vi.stubGlobal("fetch", fetch);
    await expect(startCronRun("service/1", "start-key")).resolves.toMatchObject({ run_id: "427" });
    await expect(startCronRun("service/1", "new-key")).rejects.toMatchObject({ status: 200 });
    await expect(fetchCronRuns({ service_name: "ops_backup" })).rejects.toMatchObject({ status: 202 });
    expect(fetch.mock.calls[0]).toEqual(["/api/v1/swarm/services/service%2F1/cron/runs", {
      method: "POST",
      headers: { "Idempotency-Key": "start-key" },
    }]);
  });
});
