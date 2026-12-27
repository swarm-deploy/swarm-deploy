import { createPinia } from "pinia";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { t } from "../i18n";
import { formatBytes } from "../utils/format";
import ClusterView from "./ClusterView.vue";
import NodeView from "./NodeView.vue";

const state = { collected_at: "2026-03-01T10:00:00Z", stale: false };
const nodes = ["a", "b"].map(node_id => ({ node_id, expected: true, hostname: "worker-" + node_id, volumes_state: state }));
const volumes = nodes.map(({ node_id }, index) => ({
  node_id, volume_name: "data", status: "UNUSED", attachments: [], volumes_state: state,
  references_available: true, references: [{ service_name: "db_postgres", placement: "multiple", matching_node_ids: ["a", "b"] }],
  ...(index ? { sizing_status: "PENDING" } : { sizing_status: "TIMEOUT", sized_at: "2026-02-28T12:00:00Z", size_bytes: 0 }),
}));

async function render(path: string, storageStatus = 200, inventory: object[] = [volumes[1]]) {
  const request = vi.fn(async (url: string) => {
    const { pathname, searchParams } = new URL(url, "http://localhost");
    if (pathname.endsWith("/storage") && storageStatus !== 200) return new Response(null, { status: storageStatus });
    switch (pathname) {
      case "/api/v1/cluster": return Response.json({ journal_enabled: true });
      case "/api/v1/nodes/b": return Response.json({
        id: "b", hostname: "worker-b", manager_status: "worker", status: "ready", availability: "active", labels: {},
      });
      case "/api/v1/swarm/storage": return Response.json({
        nodes, expected_nodes: 2, fresh_volumes_nodes: 2, fresh_filesystems_nodes: 0, total_volumes_count: 2,
        measured_volumes_count: 1, total_volumes_bytes: 0, unused_bytes: 0, measured_unused_volumes_count: 1, unused_volumes_count: 2,
      });
      case "/api/v1/swarm/storage/volumes":
        return Response.json({ volumes: searchParams.get("node_id") === "b" ? [volumes[1]] : volumes });
      case "/api/v1/swarm/nodes/b/storage":
        return Response.json({ node_id: "b", volumes_state: state, filesystems: [], volumes: inventory });
      case "/api/v1/swarm/nodes/b/storage/volumes/data":
        return Response.json({ summary: volumes[1], timeline: [] });
      default: return Response.json({ nodes: [], services: [], events: [] });
    }
  });
  vi.stubGlobal("fetch", request);
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: "/cluster", name: "cluster", component: ClusterView },
    { path: "/cluster/nodes/:id", name: "node-details", component: NodeView },
  ] });
  await router.push(path);
  const wrapper = mount({ template: "<div class='app-root'><RouterView /></div>" }, {
    attachTo: document.body, global: { plugins: [createPinia(), router] },
  });
  await flushPromises();
  return { wrapper, router, request };
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

it("keeps the node identity through filtering, profile dismissal and navigation", async () => {
  const { wrapper, router, request } = await render("/cluster?tab=storage");
  const table = () => wrapper.get('table[aria-label="Volumes"]');
  await vi.waitFor(() => expect(table().findAll("tbody tr")).toHaveLength(2));
  expect(table().findAll("tbody tr")[0].text()).toContain(formatBytes(0));
  expect(table().findAll("tbody tr")[1].text()).toContain(t("storage.unknown"));
  const nodeChoice = wrapper.findAll("button").find(button => button.text().includes("worker-b"));
  await nodeChoice!.trigger("click");
  await vi.waitFor(() => expect(table().findAll("tbody tr")).toHaveLength(1));
  const trigger = table().get("button");
  trigger.element.focus();
  await trigger.trigger("click");
  await flushPromises();
  expect(wrapper.get('[role="dialog"][aria-labelledby="volume-title"]').text()).toContain("db_postgres");
  expect(wrapper.get('[role="dialog"][aria-labelledby="volume-title"]').text()).toContain(t("storage.placement.multiple"));
  expect(request).toHaveBeenCalledWith("/api/v1/swarm/nodes/b/storage/volumes/data?lookback_days=7", undefined);
  document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
  await flushPromises();
  expect(wrapper.find('[role="dialog"][aria-labelledby="volume-title"]').exists()).toBe(false);
  expect(document.activeElement).toBe(trigger.element);
  expect(table().findAll("tbody tr")).toHaveLength(1);
  await table().get("a").trigger("click");
  await flushPromises();
  expect(router.currentRoute.value.fullPath).toBe("/cluster/nodes/b?tab=storage");
  expect(wrapper.text()).toContain(t("storage.unbound"));
  await table().get("button").trigger("click");
  await flushPromises();
  expect(wrapper.get('[role="dialog"][aria-labelledby="volume-title"]').text()).toContain("db_postgres");
  wrapper.unmount();
});

it.each(["/cluster?tab=storage", "/cluster/nodes/b?tab=storage"])("keeps other tabs usable with an old journal at %s", async path => {
  const { wrapper, router } = await render(path, 503);
  expect(wrapper.get('[role="alert"]').text()).toContain(t("storage.unavailable"));
  await wrapper.get('[role="tab"]').trigger("click");
  await flushPromises();
  expect(router.currentRoute.value.query.tab).toBeUndefined();
  wrapper.unmount();
});

it("filters bound and unbound volumes together and restores the entire inventory", async () => {
  const { wrapper } = await render("/cluster/nodes/b?tab=storage", 200, [
    volumes[1], { ...volumes[1], volume_name: "orders_pgdata", fs_mount_point: "/srv" },
  ]);
  const names = () => wrapper.get('table[aria-label="Volumes"]').findAll('button[aria-haspopup="dialog"]').map(button => button.text());
  const choose = async (label: string) => {
    await wrapper.get('summary[aria-label="Filesystem"]').trigger("click");
    await wrapper.findAll("button").find(button => button.text() === label)!.trigger("click");
  };
  expect(names()).toEqual(["data", "orders_pgdata"]);
  await choose("/srv");
  expect(names()).toEqual(["orders_pgdata"]);
  await choose(t("storage.unbound"));
  expect(names()).toEqual(["data"]);
  await choose(t("storage.allFilesystems"));
  expect(names()).toEqual(["data", "orders_pgdata"]);
  wrapper.unmount();
});
