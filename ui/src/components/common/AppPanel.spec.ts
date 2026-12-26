import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import AppPanel from "./AppPanel.vue";

describe("AppPanel", () => {
  it("renders optional header and content slots", () => {
    const wrapper = mount(AppPanel, {
      slots: {
        header: "Panel header",
        default: "Panel content",
      },
    });

    expect(wrapper.get("header").text()).toBe("Panel header");
    expect(wrapper.text()).toContain("Panel content");
  });

  it("omits optional regions when their slots are absent", () => {
    const wrapper = mount(AppPanel, { slots: { default: "Panel content" } });

    expect(wrapper.find("header").exists()).toBe(false);
    expect(wrapper.text()).toBe("Panel content");
  });
});
