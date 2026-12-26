import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import AppStatusBadge from "./AppStatusBadge.vue";

describe("AppStatusBadge", () => {
  it("hides the decorative indicator from assistive technology", () => {
    const wrapper = mount(AppStatusBadge, {
      props: { dot: true },
      slots: { default: "Unknown" },
    });

    expect(wrapper.get(".app-status-badge-dot").attributes("aria-hidden")).toBe("true");
    expect(wrapper.text()).toBe("Unknown");
  });
});
