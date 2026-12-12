import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { SecretManagerInfo } from "../../api/types";
import SecretManagerCard from "./SecretManagerCard.vue";

const wrappers: Array<{ unmount: () => void }> = [];

function manager(overrides: Partial<SecretManagerInfo> = {}): SecretManagerInfo {
  return {
    stack: "infra",
    service: "cloud-secrets",
    kind: "cloud-secrets",
    controllable: true,
    available: true,
    provider: {
      name: "Cloud.ru Secret Manager",
      links: {
        doc: "https://cloud.ru/docs/secret-manager/",
        manager: "https://console.cloud.ru/spa/secret-manager/list?projectId=project-id",
      },
    },
    last_sync_at: "2026-09-30T00:58:00Z",
    next_sync_at: "2026-09-30T01:03:00Z",
    ...overrides,
  };
}

function mountCard(
  props: {
    manager: SecretManagerInfo;
    managedCount: number;
    syncing?: boolean;
    syncError?: string;
    feedback?: string;
  },
  attachTo?: HTMLElement,
) {
  const wrapper = mount(SecretManagerCard, {
    props,
    attachTo,
    global: { stubs: { RouterLink: true } },
  });
  wrappers.push(wrapper);
  return wrapper;
}

describe("SecretManagerCard", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-09-30T01:00:00Z"));
  });

  afterEach(() => {
    wrappers.forEach((wrapper) => wrapper.unmount());
    wrappers.length = 0;
    vi.useRealTimers();
    document.body.innerHTML = "";
  });

  it("renders a compact operational row and opens details in a Drawer", async () => {
    const wrapper = mountCard({ manager: manager(), managedCount: 12 }, document.body);

    expect(wrapper.get(".secret-manager-row-copy strong").text()).toBe("Cloud.ru Secret Manager");
    expect(wrapper.get(".secret-manager-row-copy > span").text()).toBe("12 secrets · 2 min ago");
    expect(wrapper.get(".secret-manager-badge--healthy").text()).toBe("Healthy");
    expect(wrapper.find(".app-drawer-layer").exists()).toBe(false);

    await wrapper.get(".secret-manager-row").trigger("click");
    await flushPromises();

    expect(wrapper.get(".app-drawer-panel").attributes("aria-labelledby")).toBe("secret-manager-infra-cloud-secrets-title");
    expect(wrapper.get(".secret-manager-drawer-heading h2").text()).toBe("Cloud.ru Secret Manager");
    expect(wrapper.text()).toContain("Provides externally managed secrets");
    expect(wrapper.findAll(".secret-manager-details dd").map((item) => item.text())).toEqual(["12", "2 min ago", "in 3 min"]);
    expect(wrapper.get(".secret-manager-manage").attributes()).toMatchObject({
      href: "https://console.cloud.ru/spa/secret-manager/list?projectId=project-id",
      target: "_blank",
      rel: "noopener noreferrer",
    });
    expect(wrapper.get(".secret-manager-docs").attributes()).toMatchObject({
      href: "https://cloud.ru/docs/secret-manager/",
      target: "_blank",
      rel: "noopener noreferrer",
    });
    expect(wrapper.get(".secret-manager-sync").text()).toBe("Sync");
    expect(wrapper.find(".secret-manager-sync svg").exists()).toBe(false);
  });

  it("omits missing optional links and sync metadata", async () => {
    const wrapper = mountCard({
      manager: manager({ provider: undefined, last_sync_at: undefined, next_sync_at: undefined, version: undefined }),
      managedCount: 0,
    });

    expect(wrapper.get(".secret-manager-row-copy strong").text()).toBe("cloud-secrets Secret Manager");
    expect(wrapper.get(".secret-manager-row-copy > span").text()).toBe("0 secrets · Never synced");
    await wrapper.get(".secret-manager-row").trigger("click");

    expect(wrapper.find(".secret-manager-docs").exists()).toBe(false);
    expect(wrapper.find(".secret-manager-manage").exists()).toBe(false);
    expect(wrapper.findAll(".secret-manager-details dd").map((item) => item.text())).toEqual(["0", "Never synced", "n/a"]);
    expect(wrapper.text()).not.toContain("undefined");
  });

  it.each([
    {
      links: { doc: "https://cloud.ru/docs/secret-manager/" },
      hasDocs: true,
      hasManage: false,
    },
    {
      links: { manager: "https://console.cloud.ru/secret-manager" },
      hasDocs: false,
      hasManage: true,
    },
    {
      links: undefined,
      hasDocs: false,
      hasManage: false,
    },
  ])("renders only available provider links in the Drawer", async ({ links, hasDocs, hasManage }) => {
    const wrapper = mountCard({
      manager: manager({ provider: { name: "Cloud.ru Secret Manager", links } }),
      managedCount: 12,
    });

    await wrapper.get(".secret-manager-row").trigger("click");
    expect(wrapper.find(".secret-manager-docs").exists()).toBe(hasDocs);
    expect(wrapper.find(".secret-manager-manage").exists()).toBe(hasManage);
  });

  it("renders and disables the Syncing state without a synchronization icon", async () => {
    const wrapper = mountCard({ manager: manager(), managedCount: 12, syncing: true });

    expect(wrapper.get(".secret-manager-badge--syncing").text()).toBe("Syncing…");
    await wrapper.get(".secret-manager-row").trigger("click");
    const sync = wrapper.get<HTMLButtonElement>(".secret-manager-sync");
    expect(sync.element.disabled).toBe(true);
    expect(sync.text()).toBe("Syncing…");
    expect(sync.find("svg").exists()).toBe(false);
    expect(wrapper.findAll(".secret-manager-spinner")).toHaveLength(3);
  });

  it("emits synchronization from the Drawer", async () => {
    const wrapper = mountCard({ manager: manager(), managedCount: 12 });

    await wrapper.get(".secret-manager-row").trigger("click");
    await wrapper.get(".secret-manager-sync").trigger("click");
    expect(wrapper.emitted("sync")).toHaveLength(1);
  });

  it.each([
    {
      label: "Error",
      props: { manager: manager(), managedCount: 12, syncError: "Sync failed" },
      badgeClass: ".secret-manager-badge--error",
      message: "Sync failed",
      disabled: false,
    },
    {
      label: "Unavailable",
      props: {
        manager: manager({ available: false, error: "Controller is unavailable" }),
        managedCount: 12,
        syncError: "",
      },
      badgeClass: ".secret-manager-badge--unavailable",
      message: "Controller is unavailable",
      disabled: true,
    },
  ])("renders the $label state in the row and Drawer", async ({ label, props, badgeClass, message, disabled }) => {
    const wrapper = mountCard(props);

    expect(wrapper.get(badgeClass).text()).toBe(label);
    expect(wrapper.get(".secret-manager-row-copy > span").text()).toBe(message);
    await wrapper.get(".secret-manager-row").trigger("click");
    expect(wrapper.get(".secret-manager-message").text()).toBe(message);
    expect(wrapper.get<HTMLButtonElement>(".secret-manager-sync").element.disabled).toBe(disabled);
  });
});
