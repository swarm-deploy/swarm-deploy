import { mount } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import { describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { useConfigStore } from "../../stores/config";
import SidebarNav from "./SidebarNav.vue";

vi.hoisted(() => {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
    }),
  });
});

describe("SidebarNav", () => {
  it("gates the localized Cron link on the startup config", async () => {
    const pinia = createPinia();
    const router = createRouter({
      history: createMemoryHistory(),
      routes: ["/overview", "/realtime", "/graph", "/cluster", "/networks", "/secrets", "/events", "/cron"]
        .map((path) => ({ path, component: { template: "<div />" } })),
    });
    await router.push("/overview");
    const wrapper = mount(SidebarNav, {
      props: { currentUserLabel: "User", collapsed: false },
      global: { plugins: [pinia, router] },
    });
    const store = useConfigStore(pinia);
    expect(wrapper.find('a[href="/cron"]').exists()).toBe(false);
    store.cronEnabled = true;
    await wrapper.vm.$nextTick();
    expect(wrapper.get('a[href="/cron"]').attributes("aria-label")).toBe("Cron");
    store.cronEnabled = false;
    await wrapper.vm.$nextTick();
    expect(wrapper.find('a[href="/cron"]').exists()).toBe(false);
    wrapper.unmount();
  });

  it("closes the user menu when clicking outside it", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/overview", component: { template: "<div />" } }],
    });
    await router.push("/overview");
    await router.isReady();

    const wrapper = mount(SidebarNav, {
      attachTo: document.body,
      props: { currentUserLabel: "User", collapsed: false },
      global: { plugins: [pinia, router] },
    });
    const userMenu = wrapper.find(".sidebar-user-menu").element as HTMLDetailsElement;
    userMenu.open = true;

    wrapper.find(".sidebar-settings-menu").element.dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
    expect(userMenu.open).toBe(true);

    document.body.dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
    expect(userMenu.open).toBe(false);

    wrapper.unmount();
  });
});
