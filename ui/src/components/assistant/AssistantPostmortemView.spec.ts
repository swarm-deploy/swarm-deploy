import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { getAssistantPostmortem } from "../../api/assistant";
import { ApiError } from "../../api/client";
import type { AssistantPostmortem } from "../../api/types";
import { i18n } from "../../i18n";
import { triggerBlobDownload } from "../../utils/download";
import AssistantPostmortemView from "./AssistantPostmortemView.vue";

vi.mock("../../api/assistant", () => ({ getAssistantPostmortem: vi.fn() }));
vi.mock("../../utils/download", () => ({ triggerBlobDownload: vi.fn() }));

const writeText = vi.fn();
beforeEach(() => {
  writeText.mockClear();
  vi.stubGlobal("navigator", { clipboard: { writeText } });
});
afterEach(() => { vi.unstubAllGlobals(); });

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
  const component = { template: "<div />" };
  const router = createRouter({
    history: createMemoryHistory("/swarm"),
    routes: [
      { path: "/", component },
      { path: "/services/:stack/:service", name: "service-details", component },
      { path: "/stacks/:stack", name: "stack-details", component },
      { path: "/events", name: "events", component },
      { path: "/deployments", name: "deployments", component },
    ],
  });
  return mount(AssistantPostmortemView, {
    props: { artifactId: postmortem.id },
    global: { plugins: [i18n, router] },
  });
}

beforeEach(() => {
  vi.mocked(getAssistantPostmortem).mockReset().mockResolvedValue(postmortem);
  vi.mocked(triggerBlobDownload).mockClear();
  i18n.global.locale.value = "en";
});

describe("Assistant postmortem view", () => {
  it("renders the structured report once and keeps the original Markdown for copying", async () => {
    const wrapper = mountView();
    await flushPromises();

    expect(wrapper.get("article h2").text()).toBe("API outage");
    expect(wrapper.get("header").text()).not.toContain("API outage");
    expect(wrapper.get(".assistant-postmortem-summary").text()).toContain("Requests failed");
    expect(wrapper.get(".assistant-postmortem-resources").text()).toContain("prod/api");
    expect(wrapper.get(".assistant-postmortem-resources a").attributes("href")).toBe("/swarm/services/prod/api");
    expect(wrapper.findAll("h3").map(heading => heading.text())).toEqual(["Impact", "Root cause", "Resolution"]);
    expect(wrapper.get(".period").text()).toContain("30m");
    expect(wrapper.findAll("footer time")).toHaveLength(1);
    expect(wrapper.text()).not.toContain("alert(1)");

    await wrapper.get('[aria-label="Copy postmortem Markdown"]').trigger("click");
    expect(writeText).toHaveBeenCalledExactlyOnceWith(postmortem.markdown);
    await wrapper.get(".assistant-postmortem-source").trigger("click");
    expect(wrapper.emitted("openChat")).toEqual([["chat-1"]]);
    await wrapper.get('[aria-label="Back from artifact"]').trigger("click");
    expect(wrapper.emitted("back")).toHaveLength(1);
  });

  it("hides empty sections and keeps the title, summary and resource visible once", async () => {
    vi.mocked(getAssistantPostmortem).mockResolvedValueOnce({
      ...postmortem, impact: "", root_cause: "  ", resolution: "",
      incident_started_at: undefined, incident_ended_at: undefined,
      markdown: "# API outage\n\nRequests failed during deployment\n\nprod/api\n\n_Not established._",
    });
    const wrapper = mountView();
    await flushPromises();

    for (const value of [postmortem.title, postmortem.summary, "prod/api"]) {
      expect(wrapper.text().split(value)).toHaveLength(2);
    }
    expect(wrapper.find("article section, .period").exists()).toBe(false);
    expect(wrapper.text()).not.toContain("Not established");
  });

  it("shows localized timeline, actions and related objects after the resolution", async () => {
    i18n.global.locale.value = "ru";
    vi.mocked(getAssistantPostmortem).mockResolvedValueOnce({
      ...postmortem,
      resources: [{ stack: "prod", service: "" }, { stack: "", service: "external" }],
      timeline: [
        { at: postmortem.incident_started_at, description: "**Failed**", assumption: false },
        { description: "<script>alert(1)</script>", assumption: true },
      ],
      corrective_actions: [
        { description: "Test", status: "in_progress", owner: "Alex", due_at: postmortem.incident_ended_at },
        { description: "Revert", status: "completed" },
      ],
      references: { alert_ids: ["a-1"], deployment_ids: ["d-2"] },
      updated_at: "2026-12-03T08:30:00Z",
    });
    const wrapper = mountView();
    await flushPromises();

    expect(wrapper.findAll("h3").map(heading => heading.text())).toEqual([
      "Влияние", "Корневая причина", "Устранение", "Хронология", "Корректирующие действия", "Связанные объекты",
    ]);
    expect(wrapper.get(".timeline strong").text()).toBe("Failed");
    expect(wrapper.findAll(".timeline time")).toHaveLength(1);
    expect(wrapper.get(".timeline .app-status-badge").text()).toBe("Предположение");
    expect(wrapper.find("script").exists()).toBe(false);
    expect(wrapper.get(".timeline").text()).toContain("<script>alert(1)</script>");
    expect(wrapper.get(".app-status-badge--info").text()).toBe("В работе");
    expect(wrapper.get(".app-status-badge--success").text()).toBe("Выполнено");
    expect(wrapper.get(".action-details").text()).toContain("Ответственный: Alex");
    expect(wrapper.get(".action-details time").attributes("datetime")).toBe(postmortem.incident_ended_at);
    expect(wrapper.findAll("footer time")).toHaveLength(2);
    expect(wrapper.findAll("article a").map(link => link.attributes("href"))).toEqual([
      "/swarm/stacks/prod", "/swarm/events?tab=alerts&alert_id=a-1", "/swarm/deployments?deployment_id=d-2",
    ]);
    expect(wrapper.text()).toContain("external");
  });

  it.each([
    ["en", "Download postmortem (.md)"],
    ["ru", "Скачать постмортем (.md)"],
  ] as const)("downloads the original Markdown in %s", async (locale, label) => {
    i18n.global.locale.value = locale;
    const wrapper = mountView();
    await flushPromises();
    const button = wrapper.get(`button[aria-label="${label}"]`);
    expect(button.attributes("title")).toBe(label);
    await button.trigger("click");
    expect(triggerBlobDownload).toHaveBeenCalledTimes(1);
    const [blob, name] = vi.mocked(triggerBlobDownload).mock.calls[0];
    expect(name).toBe(`postmortem-${postmortem.id}.md`);
    expect(blob.type).toBe("text/markdown;charset=utf-8");
    expect(await blob.text()).toBe(postmortem.markdown);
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
    expect(wrapper.get("article h2").text()).toBe("API outage");
    expect(getAssistantPostmortem).toHaveBeenCalledTimes(2);
  });
});
