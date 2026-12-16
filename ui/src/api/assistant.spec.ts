import { afterEach, expect, it, vi } from "vitest";

import { renameAssistantChat } from "./assistant";

afterEach(() => vi.unstubAllGlobals());

it("renames an encoded assistant chat through the title endpoint", async () => {
  const fetch = vi.fn().mockResolvedValue({
    ok: true,
    status: 200,
    json: async () => ({ title: "Normalized title" }),
  });
  vi.stubGlobal("fetch", fetch);

  await expect(renameAssistantChat("chat/id", "  Normalized title  ")).resolves.toEqual({
    title: "Normalized title",
  });
  expect(fetch).toHaveBeenCalledExactlyOnceWith("/api/v1/assistant/chats/chat%2Fid/title", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ title: "  Normalized title  " }),
  });
});
