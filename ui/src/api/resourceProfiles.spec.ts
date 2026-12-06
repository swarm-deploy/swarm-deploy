import { afterEach, describe, expect, it, vi } from "vitest";
import { fetchNodeTopConsumers, fetchServiceResourceProfile, fetchTaskResourceTimeline } from "./resourceProfiles";

afterEach(() => {
  document.getElementById("swarm-deploy-runtime-config")?.remove();
  vi.unstubAllGlobals();
});
describe("resource profile API", () => {
  it("uses the configured base path, encoded selectors and expected query names/defaults", async () => {
    const element = document.createElement("script");
    element.id = "swarm-deploy-runtime-config";
    element.type = "application/json";
    element.textContent = JSON.stringify({ basePath: "/infra" });
    document.head.append(element);
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: () => Promise.resolve({}) });
    vi.stubGlobal("fetch", fetchMock);
    await fetchServiceResourceProfile("prod/api");
    await fetchTaskResourceTimeline("task 1", "7d");
    await fetchNodeTopConsumers("node/1", "1h", 10, "cpu_max");
    expect(fetchMock).toHaveBeenNthCalledWith(1, "/infra/api/v1/swarm/services/prod%2Fapi/resource-profile?window=24h", undefined);
    expect(fetchMock).toHaveBeenNthCalledWith(2, "/infra/api/v1/swarm/tasks/task%201/resource-timeline?window=7d", undefined);
    expect(fetchMock).toHaveBeenNthCalledWith(3, "/infra/api/v1/nodes/node%2F1/top-consumers?window=1h&limit=10&sortBy=cpu_max", undefined);
  });
});
