import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, ref } from "vue";

import AppDrawer from "./AppDrawer.vue";
import AppModal from "./AppModal.vue";

const wrappers: Array<{ unmount: () => void }> = [];

afterEach(() => {
  vi.useRealTimers();
  wrappers.forEach((wrapper) => wrapper.unmount());
  wrappers.length = 0;
  document.body.innerHTML = "";
});

function drawer(props = {}) {
  const wrapper = mount(AppDrawer, {
    props: { open: true, labelledby: "drawer-title", ...props },
    slots: {
      title: '<h2 id="drawer-title">Details</h2>',
      default: '<input aria-label="Value" /><button>Action</button>',
      footer: '<button class="footer-action">Save</button>',
    },
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return wrapper;
}

function key(key: string, shiftKey = false) {
  document.dispatchEvent(new KeyboardEvent("keydown", { key, shiftKey, bubbles: true, cancelable: true }));
}

function pointer(element: Element, type: string, clientY: number) {
  element.dispatchEvent(Object.assign(new Event(type, { bubbles: true, cancelable: true }), {
    button: 0,
    clientY,
    isPrimary: true,
    pointerId: 1,
  }));
}

describe("AppDrawer", () => {
  it("closes from the button, backdrop and Escape while retaining dialog semantics", async () => {
    const wrapper = drawer();
    await flushPromises();

    expect(wrapper.get('[role="dialog"]').attributes("aria-labelledby")).toBe("drawer-title");
    expect(wrapper.find(".app-drawer-body").exists()).toBe(true);
    expect(wrapper.find(".app-drawer-footer").exists()).toBe(true);
    await wrapper.get(".app-drawer-close").trigger("click");
    await wrapper.get(".app-drawer-backdrop").trigger("click");
    key("Escape");
    expect(wrapper.emitted("close")).toHaveLength(3);
  });

  it("blocks every dismissal route while closing is disabled", async () => {
    const wrapper = drawer({ closeDisabled: true });
    await wrapper.get(".app-drawer-backdrop").trigger("click");
    key("Escape");

    expect(wrapper.get(".app-drawer-close").attributes("disabled")).toBeDefined();
    expect(wrapper.emitted("close")).toBeUndefined();
  });

  it("focuses the requested control, traps focus and restores the opener", async () => {
    const opener = document.createElement("button");
    document.body.append(opener);
    opener.focus();
    const wrapper = drawer({ initialFocus: "input" });
    await flushPromises();

    expect(document.activeElement).toBe(wrapper.get("input").element);
    wrapper.get<HTMLButtonElement>(".app-drawer-close").element.focus();
    key("Tab", true);
    expect(document.activeElement).toBe(wrapper.get(".footer-action").element);
    await wrapper.setProps({ open: false });
    expect(document.activeElement).toBe(opener);
  });

  it("shares topmost-dialog ownership with AppModal", async () => {
    const host = defineComponent({
      components: { AppDrawer, AppModal },
      setup: () => ({ drawerOpen: ref(true), modalOpen: ref(false) }),
      template: `<AppDrawer :open="drawerOpen" labelledby="drawer-title" @close="drawerOpen = false">
        <template #title><h2 id="drawer-title">Drawer</h2></template>
        <button id="open-modal" @click="modalOpen = true">Open modal</button>
      </AppDrawer>
      <AppModal :open="modalOpen" labelledby="modal-title" @close="modalOpen = false">
        <template #title><h2 id="modal-title">Modal</h2></template>
      </AppModal>`,
    });
    const wrapper = mount(host, { attachTo: document.body });
    wrappers.push(wrapper);
    await wrapper.get("#open-modal").trigger("click");
    await flushPromises();

    expect(wrapper.get(".app-drawer-layer").attributes("inert")).toBeDefined();
    key("Escape");
    await flushPromises();
    expect(wrapper.find(".modal").exists()).toBe(false);
    expect(wrapper.get(".app-drawer-layer").attributes("inert")).toBeUndefined();
  });

  it("closes when its mobile handle is dragged down", () => {
    const wrapper = drawer();
    const dragZone = wrapper.get(".app-drawer-drag-zone");

    pointer(dragZone.element, "pointerdown", 100);
    pointer(dragZone.element, "pointermove", 190);
    pointer(dragZone.element, "pointerup", 190);
    expect(wrapper.emitted("close")).toHaveLength(1);
  });

  it("follows a short slow drag and returns to its starting position", async () => {
    vi.useFakeTimers();
    const wrapper = drawer();
    const dragZone = wrapper.get(".app-drawer-drag-zone");
    const panel = wrapper.get<HTMLElement>('[role="dialog"]').element;
    const initialTransform = panel.style.transform;

    pointer(dragZone.element, "pointerdown", 100);
    vi.advanceTimersByTime(70);
    pointer(dragZone.element, "pointermove", 120);
    await wrapper.vm.$nextTick();
    expect(panel.style.transform).not.toBe(initialTransform);

    pointer(dragZone.element, "pointerup", 120);
    await wrapper.vm.$nextTick();
    expect(panel.style.transform).toBe(initialTransform);
    expect(wrapper.emitted("close")).toBeUndefined();
  });
});
