import { afterEach, expect, it, vi } from "vitest";

import { fetchNetwork, fetchNetworks } from "./cluster";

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
