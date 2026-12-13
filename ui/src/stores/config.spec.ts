import { createPinia } from "pinia";
import { afterEach, expect, it, vi } from "vitest";
import { useConfigStore } from "./config";

afterEach(() => vi.unstubAllGlobals());

it.each([true, false, undefined])("loads cronEnabled=%s and log links together", async (cronEnabled) => {
  const links = { "trace-id": "https://tracer.example/{value}" };
  const fetch = vi.fn().mockResolvedValue(Response.json({ web: { ui: { cronEnabled, logViewer: { linkFields: links } } } }));
  vi.stubGlobal("fetch", fetch);
  const store = useConfigStore(createPinia());

  expect(store.cronEnabled).toBe(false);
  await store.load();
  expect(fetch).toHaveBeenCalledExactlyOnceWith("/api/v1/config", undefined);
  expect(store.cronEnabled).toBe(cronEnabled ?? false);
  expect(store.logLinkFields).toEqual(links);
});
