import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { fetchClusterInfo, fetchNodes } from "../api/cluster";
import type { NodeInfo } from "../api/types";
import { i18n } from "../i18n";
import ClusterView from "./ClusterView.vue";

vi.mock("../api/cluster", () => ({
  fetchClusterInfo: vi.fn(),
  fetchNodes: vi.fn(),
  fetchClusterJournalEvents: vi.fn().mockResolvedValue({ events: [] }),
  fetchClusterJournalEvent: vi.fn(),
  addNodeLabel: vi.fn(),
  updateNodeLabel: vi.fn(),
  deleteNodeLabel: vi.fn(),
}));

vi.mock("../api/services", () => ({ fetchServices: vi.fn().mockResolvedValue({ services: [] }) }));

vi.mock("vue-router", () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: vi.fn() }),
}));

function node(partial: Partial<NodeInfo>): NodeInfo {
  return {
    id: "old-worker",
    hostname: "worker-1",
    status: "down",
    availability: "active",
    manager_status: "worker",
    engine_version: "29.8.1",
    platform_os: "linux",
    platform_architecture: "x86_64",
    addr: "192.0.2.10",
    cpu_nano: 2_000_000_000,
    memory_bytes: 4_000_000_000,
    ...partial,
  };
}

async function render(nodes: NodeInfo[], attachTo?: HTMLElement) {
  vi.mocked(fetchClusterInfo).mockResolvedValue({ journal_enabled: false });
  vi.mocked(fetchNodes).mockResolvedValue({ nodes });
  const wrapper = mount(ClusterView, { attachTo });
  await flushPromises();
  return wrapper;
}

describe("ClusterView stale worker hint", () => {
  beforeEach(() => {
    vi.mocked(fetchClusterInfo).mockReset();
    vi.mocked(fetchNodes).mockReset();
  });

  it("shows an informational hint only on a Down worker that shares a hostname with a different Ready worker", async () => {
    const wrapper = await render([
      node({ id: "old-worker", hostname: "worker-1", status: "down" }),
      node({ id: "new-worker", hostname: "worker-1", status: "ready" }),
    ]);

    const hints = wrapper.findAll(".node-stale-hint");
    expect(hints).toHaveLength(1);
    expect(hints[0].text()).toContain("Possible stale worker entry");
    expect(hints[0].text()).toContain("docker node ls");
    expect(hints[0].element.closest(".node-card")?.querySelector(".node-state-text")?.textContent).toBe("down");
    expect(wrapper.findAll(".node-card")).toHaveLength(2);
    wrapper.unmount();
  });

  it("does not suggest stale nodes for missing, disconnected, or manager replacements", async () => {
    const wrapper = await render([
      node({ id: "alone", hostname: "alone", status: "down" }),
      node({ id: "old-down", hostname: "both-down", status: "down" }),
      node({ id: "new-down", hostname: "both-down", status: "down" }),
      node({ id: "old-manager", hostname: "manager-1", status: "down", manager_status: "unreachable" }),
      node({ id: "ready-manager", hostname: "manager-1", status: "ready", manager_status: "leader" }),
      node({ id: "old-worker-2", hostname: "with-manager", status: "down" }),
      node({ id: "ready-manager-2", hostname: "with-manager", status: "ready", manager_status: "reachable" }),
      node({ id: "unknown", hostname: "unknown-status", status: "unknown" }),
      node({ id: "ready-unknown", hostname: "unknown-status", status: "ready" }),
    ]);

    expect(wrapper.findAll(".node-stale-hint")).toHaveLength(0);
    wrapper.unmount();
  });

  it("makes the node card a link while keeping label controls separate", async () => {
    const wrapper = await render([node({ id: "node-1", hostname: "worker-1" })]);
    const card = wrapper.get(".node-card");
    expect(card.get(".node-card-link").attributes("aria-label")).toBe("Open node worker-1");
    expect(card.get(".node-name").find("a").exists()).toBe(false);
    expect(card.get(".node-label-add").element.closest("a")).toBeNull();
    expect(card.get(".node-label-add").attributes("aria-label")).toBe("Add label");
    expect(card.get(".node-label-add").attributes("title")).toBe("Add label");
    expect(card.get(".node-label-add").text()).toBe("");
    expect(card.get(".node-label-add svg").attributes("aria-hidden")).toBe("true");
    wrapper.unmount();

    i18n.global.locale.value = "ru";
    const russian = await render([node({ id: "node-1", hostname: "worker-1" })]);
    expect(russian.get(".node-card-link").attributes("aria-label")).toBe("Открыть узел worker-1");
    expect(russian.get(".node-label-add").attributes("aria-label")).toBe("Добавить метку");
    expect(russian.get(".node-label-add").attributes("title")).toBe("Добавить метку");
    russian.unmount();
    i18n.global.locale.value = "en";
  });

  it.each([
    { os: "linux", architecture: "x86_64", expected: "linux/x86_64" },
    { os: "linux", architecture: "aarch64", expected: "linux/aarch64" },
    { os: "linux", architecture: "", expected: "linux" },
    { os: "", architecture: "arm64", expected: "arm64" },
    { os: "", architecture: "", expected: "n/a" },
    { os: undefined, architecture: undefined, expected: "n/a" },
  ])("renders available platform information ($expected)", async ({ os, architecture, expected }) => {
    const wrapper = await render([node({ platform_os: os, platform_architecture: architecture })]);
    const platform = wrapper.findAll(".node-meta-row").find((row) => row.get(".node-meta-key").text() === "Platform");
    expect(platform?.get(".node-meta-value").text()).toBe(expected);
    wrapper.unmount();
  });

  it("localizes platform and renders compact label controls without losing label values", async () => {
    i18n.global.locale.value = "ru";
    const wrapper = await render([node({
      status: "ready", manager_status: "leader", labels: { frontend: "true" },
    })]);
    try {
      expect(wrapper.get(".node-role").text()).toBe("Лидер");
      const platform = wrapper.findAll(".node-meta-row").find((row) => row.get(".node-meta-key").text() === "Платформа");
      expect(platform?.get(".node-meta-value").text()).toBe("linux/x86_64");
      const label = wrapper.get(".node-label-list--compact .node-label-chip");
      expect(label.text()).toBe("frontend=true");
      expect(label.get(".node-label-value").text()).toBe("=true");
    } finally {
      wrapper.unmount();
      i18n.global.locale.value = "en";
    }
  });

  it.each([
    { selector: ".node-label-add", title: "Add label", readonly: false },
    { selector: ".node-label-chip", title: "Edit label", readonly: true },
  ])("renders $title outside the animated card and restores focus on close", async ({ selector, title, readonly }) => {
    const root = document.createElement("div");
    root.className = "app-root";
    document.body.append(root);
    const wrapper = await render([
      node({ id: "node-1", hostname: "worker-1", labels: { frontend: "true" } }),
      node({ id: "node-2", hostname: "worker-2" }),
    ], root);
    try {
      const opener = wrapper.get<HTMLButtonElement>(selector);
      opener.element.focus();
      await opener.trigger("click");
      await flushPromises();

      const modal = root.querySelector<HTMLElement>(".modal");
      expect(modal?.parentElement).toBe(root);
      expect(wrapper.find(".node-card .modal").exists()).toBe(false);
      const dialog = modal?.querySelector('[role="dialog"]');
      expect(dialog?.querySelector("h2")?.textContent).toBe(title);
      expect(dialog?.querySelector<HTMLInputElement>("input")?.readOnly).toBe(readonly);
      expect(dialog?.contains(document.activeElement)).toBe(true);

      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
      await flushPromises();
      expect(root.querySelector(".modal")).toBeNull();
      expect(document.activeElement).toBe(opener.element);
    } finally {
      wrapper.unmount();
      root.remove();
    }
  });

  it("ignores empty hostnames and matches hostnames case-insensitively", async () => {
    const wrapper = await render([
      node({ id: "old", hostname: "WORKER-2", status: "down" }),
      node({ id: "ready", hostname: "worker-2", status: "ready" }),
      node({ id: "empty-old", hostname: "", status: "down" }),
      node({ id: "empty-ready", hostname: "", status: "ready" }),
    ]);

    expect(wrapper.findAll(".node-stale-hint")).toHaveLength(1);
    wrapper.unmount();
  });

  it("adds Storage and Events tabs only when Node Journal is configured", async () => {
    vi.mocked(fetchClusterInfo).mockResolvedValue({ journal_enabled: true });
    vi.mocked(fetchNodes).mockResolvedValue({ nodes: [] });

    const wrapper = mount(ClusterView);
    await flushPromises();

    expect(wrapper.find(".cluster-header h2").text()).toBe("Cluster");
    expect(wrapper.findAll('[role="tab"]').map((tab) => tab.text())).toEqual(["Nodes", "Storage", "Events"]);
    expect(wrapper.find(".nodes-header").exists()).toBe(false);
    expect(wrapper.find(".node-events-header").exists()).toBe(false);
    wrapper.unmount();
  });
});
