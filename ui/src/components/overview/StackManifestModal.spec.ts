import { createPinia, setActivePinia } from "pinia";
import { mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it } from "vitest";

import { useOverviewStore } from "../../stores/overview";
import StackManifestModal from "./StackManifestModal.vue";

function render(composeFile = "deploy/production/compose.yaml") {
  const pinia = createPinia();
  setActivePinia(pinia);
  const store = useOverviewStore();
  store.stackManifestModalOpen = true;
  store.stackManifestStack = "app";
  store.stackManifestComposeFile = composeFile;
  store.stackManifestDesired = "services:\n  api:\n    image: api:2";
  store.stackManifestLive = "services:\n  api:\n    image: api:1";
  return mount(StackManifestModal, { global: { plugins: [pinia] } });
}

beforeEach(() => document.body.replaceChildren());

describe("StackManifestModal", () => {
  it("shows the comparison title, Compose source, tabs, and manifest viewer", async () => {
    const wrapper = render();

    expect(wrapper.get("#stack-manifest-title").text()).toBe("Stack state comparison");
    expect(wrapper.get(".manifest-source .deployment-icon").attributes("aria-hidden")).toBe("true");
    expect(wrapper.get(".manifest-source").text()).toBe("Compose: deploy/production/compose.yaml");
    expect(wrapper.findAll('[role="tab"]').map((tab) => tab.text())).toEqual(["Desired", "Live"]);
    expect(wrapper.get('.manifest-code[aria-label="Desired manifest yaml"]').text()).toContain("image: api:2");

    await wrapper.get("#live-manifest-tab").trigger("click");
    expect(wrapper.get('.manifest-code[aria-label="Live manifest yaml"]').text()).toContain("image: api:1");
    wrapper.unmount();
  });

  it("uses the translated fallback when the Compose path is absent", () => {
    const wrapper = render("");

    expect(wrapper.get(".manifest-source").text()).toBe("Compose: n/a");
    wrapper.unmount();
  });
});
