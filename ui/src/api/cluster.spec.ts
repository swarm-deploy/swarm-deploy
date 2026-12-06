import { afterEach, expect, it, vi } from "vitest";

import { fetchClusterJournalEvent, fetchClusterJournalEvents, fetchNetwork, fetchNetworks, fetchNode } from "./cluster";

afterEach(() => vi.unstubAllGlobals());

it("encodes repeated network stack filters", async () => {
  const fetch = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ networks: [] }) });
  vi.stubGlobal("fetch", fetch);

  await fetchNetworks({ stacks: ["app", "infra"] });

  expect(fetch).toHaveBeenLastCalledWith("/api/v1/networks?stack=app&stack=infra", undefined);
});

it("encodes the network identifier", async () => {
  const fetch = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ id: "network/id" }) });
  vi.stubGlobal("fetch", fetch);

  await fetchNetwork("network/id");

  expect(fetch).toHaveBeenLastCalledWith("/api/v1/networks/network%2Fid", undefined);
});

it("reads one node by its encoded identifier", async () => {
  const fetch = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ id: "node/id" }) });
  vi.stubGlobal("fetch", fetch);

  await expect(fetchNode("node/id")).resolves.toEqual({ id: "node/id" });
  expect(fetch).toHaveBeenLastCalledWith("/api/v1/nodes/node%2Fid", undefined);
});

it("preserves a network not-found response", async () => {
  const fetch = vi.fn().mockResolvedValue({
    ok: false,
    status: 404,
    json: async () => ({ error_message: "Network not found" }),
  });
  vi.stubGlobal("fetch", fetch);

  await expect(fetchNetwork("missing")).rejects.toMatchObject({
    name: "ApiError",
    message: "Network not found",
    status: 404,
  });
});

it("encodes node journal filters and cursor pagination", async () => {
  const fetch = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ events: [] }) });
  vi.stubGlobal("fetch", fetch);

  await fetchClusterJournalEvents({
    from: "2026-12-04T00:00:00.000Z",
    nodeIDs: ["node-1", "node-2"],
    stackNames: ["infra"],
    serviceNames: ["infra_postgres"],
    taskIDs: ["task-1"],
    objectTypes: ["container"],
    minimumSeverity: "warning",
    limit: 100,
    cursor: "next page",
  });

  expect(fetch).toHaveBeenLastCalledWith(
    "/api/v1/cluster/events?from=2026-12-04T00%3A00%3A00.000Z"
    + "&node_id=node-1&node_id=node-2&stack_name=infra&service_name=infra_postgres"
    + "&task_id=task-1&object_type=container&minimum_severity=warning&limit=100&cursor=next+page",
    undefined,
  );
});

it("encodes a node journal event identifier", async () => {
  const fetch = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ id: "event/id" }) });
  vi.stubGlobal("fetch", fetch);

  await fetchClusterJournalEvent("event/id");

  expect(fetch).toHaveBeenLastCalledWith("/api/v1/cluster/events/event%2Fid", undefined);
});
