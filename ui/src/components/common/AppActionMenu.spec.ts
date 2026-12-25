import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";

import AppActionMenu from "./AppActionMenu.vue";

const wrappers: Array<ReturnType<typeof mount>> = [];

function render(onAction = vi.fn()) {
  const wrapper = mount({
    components: { AppActionMenu },
    setup: () => ({ onAction }),
    template: `
      <AppActionMenu label="Resource actions">
        <template #default="{ close }">
          <button type="button" @click="onAction(); close()">Pause sync</button>
        </template>
      </AppActionMenu>
    `,
  }, {
    attachTo: document.body,
  });
  wrappers.push(wrapper);
  return wrapper;
}

afterEach(() => wrappers.splice(0).forEach((wrapper) => wrapper.unmount()));

describe("AppActionMenu", () => {
  it("opens from an accessibly named trigger and renders slot content", async () => {
    const wrapper = render();
    const trigger = wrapper.get("summary");

    expect(trigger.attributes("aria-label")).toBe("Resource actions");
    expect(trigger.attributes("aria-haspopup")).toBe("menu");
    expect(trigger.text()).toBe("⋯");
    expect(wrapper.get(".app-action-menu-items").text()).toBe("Pause sync");
    await trigger.trigger("click");
    await wrapper.get("details").trigger("toggle");

    expect(wrapper.get<HTMLDetailsElement>("details").element.open).toBe(true);
    expect(trigger.attributes("aria-expanded")).toBe("true");
  });

  it("closes on Escape and outside clicks", async () => {
    const wrapper = render();
    const menu = wrapper.get<HTMLDetailsElement>("details");
    menu.element.open = true;
    await menu.trigger("toggle");

    const action = wrapper.get<HTMLButtonElement>(".app-action-menu-items button");
    action.element.focus();
    await action.trigger("keydown", { key: "Escape" });
    expect(menu.element.open).toBe(false);
    expect(document.activeElement).toBe(wrapper.get("summary").element);

    menu.element.open = true;
    await menu.trigger("toggle");
    document.body.click();
    expect(menu.element.open).toBe(false);
  });

  it("supports a labeled disclosure and closes it when disabled", async () => {
    const wrapper = mount(AppActionMenu, {
      props: { label: "Export", triggerText: "Export", disabled: true },
    });
    wrappers.push(wrapper);
    const trigger = wrapper.get("summary");
    const menu = wrapper.get<HTMLDetailsElement>("details");
    expect(trigger.text()).toBe("Export ▾");
    expect(trigger.attributes("aria-haspopup")).toBeUndefined();
    await trigger.trigger("click");
    expect(menu.element.open).toBe(false);
    await wrapper.setProps({ disabled: false });
    await trigger.trigger("click");
    expect(menu.element.open).toBe(true);
    await wrapper.setProps({ disabled: true });
    expect(menu.element.open).toBe(false);
  });

  it("lets a domain action close the menu", async () => {
    const action = vi.fn();
    const wrapper = render(action);
    const menu = wrapper.get<HTMLDetailsElement>("details");
    menu.element.open = true;
    await menu.trigger("toggle");

    await wrapper.get(".app-action-menu-items button").trigger("click");

    expect(action).toHaveBeenCalledOnce();
    expect(menu.element.open).toBe(false);
  });
});
