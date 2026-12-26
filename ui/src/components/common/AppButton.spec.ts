import { mount, RouterLinkStub } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import AppButton from "./AppButton.vue";

describe("AppButton", () => {
  it("defaults to a non-submitting button and emits clicks", async () => {
    const wrapper = mount(AppButton, { slots: { default: "Sync now" } });

    expect(wrapper.element.tagName).toBe("BUTTON");
    expect(wrapper.attributes("type")).toBe("button");

    await wrapper.trigger("click");
    expect(wrapper.emitted("click")).toHaveLength(1);
  });

  it("forwards submit type and disabled state", () => {
    const wrapper = mount(AppButton, {
      props: { type: "submit" },
      attrs: { disabled: true },
      slots: { default: "Remove" },
    });

    expect(wrapper.attributes("type")).toBe("submit");
    expect(wrapper.attributes()).toHaveProperty("disabled");
  });

  it("renders navigation actions as links", () => {
    const wrapper = mount(AppButton, {
      props: { to: "/alerts" },
      slots: { default: "View alerts" },
      global: { stubs: { RouterLink: RouterLinkStub } },
    });

    expect(wrapper.element.tagName).toBe("A");
    expect(wrapper.getComponent(RouterLinkStub).props("to")).toBe("/alerts");
  });
});
