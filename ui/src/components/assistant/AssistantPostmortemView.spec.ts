import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { getAssistantPostmortem } from "../../api/assistant";
import { ApiError } from "../../api/client";
import type { AssistantPostmortem } from "../../api/types";
import { i18n } from "../../i18n";
import { copyText } from "../../utils/clipboard";
import AssistantPostmortemView from "./AssistantPostmortemView.vue";

vi.mock("../../api/assistant", () => ({ getAssistantPostmortem: vi.fn() }));
vi.mock("../../utils/clipboard", () => ({ copyText: vi.fn().mockResolvedValue(undefined) }));

const postmortem: AssistantPostmortem = {
  id: "postmortem-1",
  source_chat_id: "chat-1",
  title: "API outage",
  summary: "Requests failed during deployment",
  resources: [{ stack: "prod", service: "api" }],
  impact: "Requests failed",
  timeline: [],
  root_cause: "Bad configuration",
  resolution: "Rolled back",
  corrective_actions: [],
  references: { alert_ids: [], deployment_ids: [] },
  markdown: "## Summary\n\n**Requests failed**\n\n<script>alert(1)</script>",
  incident_started_at: "2026-12-02T08:30:00Z",
  incident_ended_at: "2026-12-02T09:00:00Z",
  created_at: "2026-12-02T09:10:00Z",
  updated_at: "2026-12-02T09:10:00Z",
};

function mountView() {
  return mount(AssistantPostmortemView, {
    props: { artifactId: postmortem.id },
    global: { plugins: [i18n] },
  });
}

beforeEach(() => {
  vi.mocked(getAssistantPostmortem).mockReset().mockResolvedValue(postmortem);
  vi.mocked(copyText).mockClear();
  i18n.global.locale.value = "en";
});

describe("Assistant postmortem view", () => {
  it("renders safe Markdown, metadata, copy, back, and source chat actions", async () => {
    const wrapper = mountView();
    await flushPromises();

    expect(wrapper.get("h2").text()).toBe("API outage");
    expect(wrapper.get(".assistant-postmortem-summary").text()).toContain("Requests failed");
    expect(wrapper.get(".assistant-postmortem-resources").text()).toContain("prod/api");
    expect(wrapper.get(".assistant-postmortem-markdown h2").text()).toBe("Summary");
    expect(wrapper.get(".assistant-postmortem-markdown strong").text()).toBe("Requests failed");
    expect(wrapper.html()).not.toContain("<script>");
    expect(wrapper.text()).toContain("<script>alert(1)</script>");

    await wrapper.get('[aria-label="Copy postmortem Markdown"]').trigger("click");
    expect(copyText).toHaveBeenCalledExactlyOnceWith(postmortem.markdown);
    await wrapper.get(".assistant-postmortem-source").trigger("click");
    expect(wrapper.emitted("openChat")).toEqual([["chat-1"]]);
    await wrapper.get('[aria-label="Back from artifact"]').trigger("click");
    expect(wrapper.emitted("back")).toHaveLength(1);
  });

  it("renders loading and not found states", async () => {
    let reject!: (reason: unknown) => void;
    vi.mocked(getAssistantPostmortem).mockReturnValueOnce(new Promise((_, fail) => { reject = fail; }));
    const wrapper = mountView();
    expect(wrapper.get('[role="status"]').text()).toBe("Loading postmortem…");

    reject(new ApiError("missing", 404));
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain("not found");
  });

  it("retries a failed request", async () => {
    vi.mocked(getAssistantPostmortem)
      .mockRejectedValueOnce(new ApiError("Offline", 503))
      .mockResolvedValueOnce(postmortem);
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain("Offline");

    await wrapper.get(".assistant-postmortem-error button").trigger("click");
    await flushPromises();
    expect(wrapper.get("h2").text()).toBe("API outage");
    expect(getAssistantPostmortem).toHaveBeenCalledTimes(2);
  });
});
