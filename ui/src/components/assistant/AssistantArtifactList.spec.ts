import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { listAssistantArtifacts } from "../../api/assistant";
import type { AssistantArtifactCatalogItem, AssistantArtifactsResponse } from "../../api/types";
import { i18n } from "../../i18n";
import AssistantArtifactList from "./AssistantArtifactList.vue";

vi.mock("../../api/assistant", () => ({ listAssistantArtifacts: vi.fn() }));

const writeText = vi.fn();
beforeEach(() => {
  writeText.mockClear();
  vi.stubGlobal("navigator", { clipboard: { writeText } });
});
afterEach(() => { vi.unstubAllGlobals(); });

const dated = "2026-12-02T09:10:00Z";
const artifacts: AssistantArtifactCatalogItem[] = [
  artifact({ id: "postmortem-1", type: "postmortem", label: "API outage", summary: "Requests failed", created_at: dated }),
  artifact({ id: "pull-1", type: "pull_request", label: "PR #42", url: "https://example.com/pull/42", created_at: dated }),
  artifact({ id: "branch-1", type: "git_branch", label: "fix/api" }),
  artifact({ id: "future-1", type: "future_type", label: "Future output" }),
];

function artifact(overrides: Partial<AssistantArtifactCatalogItem>): AssistantArtifactCatalogItem {
  return {
    id: "artifact", type: "unknown", label: "Artifact", summary: "", url: "",
    source_chat_id: "chat-1", source_chat_title: "API investigation", ...overrides,
  };
}

function mountList() {
  return mount(AssistantArtifactList, { global: { plugins: [i18n] } });
}

beforeEach(() => {
  vi.mocked(listAssistantArtifacts).mockReset().mockResolvedValue({ artifacts });
  i18n.global.locale.value = "en";
});

describe("Assistant artifact list", () => {
  it("groups known types, keeps unknown types, and exposes artifact actions", async () => {
    const wrapper = mountList();
    await flushPromises();

    expect(wrapper.findAll(".assistant-artifact-group h3").map((item) => item.text()))
      .toEqual(["Postmortems", "Pull Requests", "Git branches", "Other"]);
    expect(wrapper.text()).toContain("Artifact · future_type");
    const external = wrapper.get<HTMLAnchorElement>('[href="https://example.com/pull/42"]');
    expect(external.attributes("target")).toBe("_blank");
    expect(external.attributes("rel")).toContain("noopener");

    await wrapper.get('[aria-label="Copy branch name"]').trigger("click");
    expect(writeText).toHaveBeenCalledExactlyOnceWith("fix/api");
    await wrapper.get('[aria-label="Open API outage"]').trigger("click");
    expect(wrapper.emitted("openArtifact")).toEqual([["postmortem-1"]]);
    await wrapper.get(".assistant-artifact-row-meta button").trigger("click");
    expect(wrapper.emitted("openChat")).toEqual([["chat-1"]]);
  });

  it("does not invent a date for a legacy artifact", async () => {
    vi.mocked(listAssistantArtifacts).mockResolvedValue({ artifacts: [artifact({ id: "legacy", type: "git_branch" })] });
    const wrapper = mountList();
    await flushPromises();

    expect(wrapper.find("time").exists()).toBe(false);
    expect(wrapper.text()).not.toContain(String(new Date().getFullYear()));
  });

  it("renders loading, empty, and retryable error states", async () => {
    let resolve!: (value: AssistantArtifactsResponse) => void;
    vi.mocked(listAssistantArtifacts).mockReturnValueOnce(new Promise((done) => { resolve = done; }));
    const wrapper = mountList();
    expect(wrapper.get('[role="status"]').text()).toBe("Loading artifacts…");

    resolve({ artifacts: [] });
    await flushPromises();
    expect(wrapper.text()).toContain("No assistant artifacts yet.");

    vi.mocked(listAssistantArtifacts).mockRejectedValueOnce(new Error("Offline"));
    await wrapper.setProps({ class: "reload" });
    wrapper.unmount();
    const failed = mountList();
    await flushPromises();
    expect(failed.get('[role="alert"]').text()).toContain("Offline");

    vi.mocked(listAssistantArtifacts).mockResolvedValueOnce({ artifacts: [] });
    await failed.get(".assistant-artifact-state-error button").trigger("click");
    await flushPromises();
    expect(failed.text()).toContain("No assistant artifacts yet.");
  });

  it("uses AppPagination cursors for next and previous pages", async () => {
    vi.mocked(listAssistantArtifacts)
      .mockResolvedValueOnce({ artifacts: [artifacts[0]], next_cursor: "cursor-2" })
      .mockResolvedValueOnce({ artifacts: [artifacts[1]] })
      .mockResolvedValueOnce({ artifacts: [artifacts[0]], next_cursor: "cursor-2" });
    const wrapper = mountList();
    await flushPromises();

    const buttons = wrapper.findAll(".app-pagination button");
    expect(buttons).toHaveLength(2);
    await buttons[1].trigger("click");
    await flushPromises();
    expect(listAssistantArtifacts).toHaveBeenNthCalledWith(2, { limit: 20, cursor: "cursor-2" });
    expect(wrapper.text()).toContain("PR #42");

    await wrapper.findAll(".app-pagination button")[0].trigger("click");
    await flushPromises();
    expect(listAssistantArtifacts).toHaveBeenNthCalledWith(3, { limit: 20, cursor: undefined });
    expect(wrapper.text()).toContain("API outage");
  });
});
