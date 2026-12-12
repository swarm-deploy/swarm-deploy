import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";

import type { AssistantArtifact } from "../../api/types";
import { i18n } from "../../i18n";
import AssistantArtifacts from "./AssistantArtifacts.vue";

afterEach(() => { i18n.global.locale.value = "en"; });

describe("Assistant artifacts", () => {
  it("uses the localized type for compact postmortems and preserves PR and branch labels", () => {
    i18n.global.locale.value = "ru";
    const artifacts: AssistantArtifact[] = [
      { id: "postmortem-1", type: "postmortem", label: "API outage 6e22b575-cd22-47ac" },
      { type: "pull_request", label: "PR #42", url: "https://example.com/pull/42" },
      { type: "git_branch", label: "fix/api" },
    ];

    const wrapper = mount(AssistantArtifacts, {
      props: { artifacts, compact: true },
      global: { plugins: [i18n] },
    });

    expect(wrapper.findAll(".assistant-artifact-value-text").map((item) => item.text()))
      .toEqual(["Постмортем", "PR #42", "fix/api"]);
  });
});
