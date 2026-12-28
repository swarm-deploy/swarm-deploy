import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { ApiError } from "../../api/client";
import * as cronApi from "../../api/cron";
import * as assistantApi from "../../api/assistant";
import type { AssistantActivity, AssistantChatHistory, AssistantChatResponse, AssistantPostmortem, AssistantSuggestion } from "../../api/types";
import { i18n } from "../../i18n";
import { openNewAssistantChat } from "../../router/assistant";
import { useAssistantStore } from "../../stores/assistant";
import { useOverviewStore } from "../../stores/overview";
import { AppModal } from "@swarm-deploy/uikit/source";
import CommitDetailsModal from "../overview/CommitDetailsModal.vue";
import { useUIStore } from "../../stores/ui";
import AssistantDrawer from "./AssistantDrawer.vue";

vi.hoisted(() => {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
    }),
  });
});

afterEach(() => {
  i18n.global.locale.value = "en";
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

const routes = [
  { path: "/services/:stack/:service", name: "service-details", component: { template: "<div />" } },
  { path: "/", component: { template: "<div />" } },
  { path: "/overview", name: "overview", component: { template: "<div />" } },
];

describe("Assistant Drawer", () => {
  it.each([
    { target: "chats", locale: "en", message: "Assistant storage is unavailable" },
    { target: "new", locale: "ru", message: "Хранилище ассистента недоступно" },
    { target: "chat-1", locale: "en", message: "Assistant storage is unavailable" },
  ] as const)("shows a storage outage for $target and retries on reopen", async ({ target, locale, message }) => {
    i18n.global.locale.value = locale;
    const failure = new ApiError("Service unavailable", 503, { error_code: "assistant_storage_unavailable" });
    const history = vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    if (target === "chats") history.mockRejectedValueOnce(failure);
    vi.spyOn(assistantApi, "getAssistantChat").mockRejectedValue(failure);
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockRejectedValue(failure);
    const router = createRouter({ history: createMemoryHistory(), routes });
    await router.push({ path: "/", query: { assistant: target } });
    const wrapper = mount(AssistantDrawer, { global: { plugins: [createPinia(), router] } });
    await flushPromises();

    expect(wrapper.get('[role="alert"]').text()).toContain(message);
    expect(wrapper.find("form").exists()).toBe(false);
    expect(wrapper.find(".assistant-history-empty").exists()).toBe(false);
    await router.push("/");
    await router.push("/?assistant=chats");
    await flushPromises();
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);
    expect(wrapper.find(".assistant-history-empty").exists()).toBe(true);
    wrapper.unmount();
  });

  it("keeps the composer available for an unrelated suggestions failure", async () => {
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockRejectedValue(new ApiError("Busy", 503));
    const router = createRouter({ history: createMemoryHistory(), routes });
    await router.push("/?assistant=new");
    const wrapper = mount(AssistantDrawer, { global: { plugins: [createPinia(), router] } });
    await flushPromises();
    expect(wrapper.find(".assistant-chat-form").exists()).toBe(true);
    wrapper.unmount();
  });

  it.each([
    { device: "mobile", coarsePointer: true, autoFocus: false },
    { device: "desktop", coarsePointer: false, autoFocus: true },
  ])("sets composer focus on opening as expected on $device", async ({ coarsePointer, autoFocus }) => {
    const mediaQuery = window.matchMedia("(pointer: coarse)");
    vi.spyOn(window, "matchMedia").mockImplementation((query) => ({
      ...mediaQuery,
      media: query,
      matches: query === "(pointer: coarse)" && coarsePointer,
    }));
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    const pinia = createPinia();
    const router = createRouter({ history: createMemoryHistory(), routes });
    await router.push("/");
    const wrapper = mount(AssistantDrawer, {
      attachTo: document.body,
      global: { plugins: [pinia, router] },
    });

    await router.push("/?assistant=new");
    await flushPromises();

    const composer = wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea").element;
    expect(document.activeElement === composer).toBe(autoFocus);
    wrapper.unmount();
  });

  it.each([
    { device: "mobile", coarsePointer: true, refocus: false },
    { device: "desktop", coarsePointer: false, refocus: true },
  ])("restores composer focus after a reply as expected on $device", async ({ coarsePointer, refocus }) => {
    const mediaQuery = window.matchMedia("(pointer: coarse)");
    vi.spyOn(window, "matchMedia").mockImplementation((query) => ({
      ...mediaQuery,
      media: query,
      matches: query === "(pointer: coarse)" && coarsePointer,
    }));
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    const pinia = createPinia();
    const router = createRouter({ history: createMemoryHistory(), routes });
    await router.push("/?assistant=new");
    const store = useAssistantStore(pinia);
    let finishReply!: () => void;
    vi.spyOn(store, "sendMessage").mockImplementation(() => new Promise((resolve) => { finishReply = resolve; }));
    const wrapper = mount(AssistantDrawer, {
      attachTo: document.body,
      global: { plugins: [pinia, router] },
    });
    await flushPromises();

    const composer = wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea");
    await composer.setValue("Check the cluster");
    await wrapper.get(".assistant-chat-form").trigger("submit");
    composer.element.blur();
    finishReply();
    await flushPromises();

    expect(document.activeElement === composer.element).toBe(refocus);
    wrapper.unmount();
  });

  it("opens Usage inside the drawer and refreshes the chat list on return", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    vi.spyOn(assistantApi, "getAssistantUsage").mockResolvedValue({ buckets: [] });
    const store = useAssistantStore();
    store.loadChats = vi.fn(async () => undefined);
    await router.push("/?assistant=chats&tab=alerts#active");

    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    const link = wrapper.get('[aria-label="Assistant usage"]');
    expect(link.attributes("href")).toBe("/?assistant=usage&tab=alerts#active");
    expect(link.element.previousElementSibling?.getAttribute("aria-label")).toBe("Artifacts");
    expect(wrapper.get('[aria-label="Artifacts"]').attributes("href"))
      .toBe("/?assistant=artifacts&tab=alerts#active");
    expect(wrapper.find('[aria-label="Search chats"]').exists()).toBe(true);

    await link.trigger("click");
    await flushPromises();
    await vi.dynamicImportSettled();
    expect(wrapper.find(".assistant-drawer .assistant-usage").exists()).toBe(true);
    expect(router.currentRoute.value.fullPath).toBe("/?assistant=usage&tab=alerts#active");
    expect(useUIStore().assistantDrawerOpen).toBe(true);
    expect(wrapper.get(".assistant-drawer-header h2").text()).toBe("Usage");
    expect(wrapper.find(".assistant-history").exists()).toBe(false);
    expect(wrapper.find("textarea").exists()).toBe(false);

    await wrapper.get('[aria-label="Back to chats"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/?assistant=chats&tab=alerts#active");
    expect(wrapper.find(".assistant-history").exists()).toBe(true);
    expect(useUIStore().assistantDrawerOpen).toBe(true);
    expect(store.loadChats).toHaveBeenCalledTimes(2);
    wrapper.unmount();
  });

  it("opens a direct Usage link without loading a chat and closes the drawer in place", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    vi.spyOn(assistantApi, "getAssistantUsage").mockResolvedValue({ buckets: [] });
    const store = useAssistantStore();
    store.openChat = vi.fn(async () => undefined);
    store.loadChats = vi.fn(async () => undefined);
    await router.push("/?assistant=usage&tab=alerts#active");

    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    await vi.dynamicImportSettled();
    expect(wrapper.find(".assistant-drawer .assistant-usage").exists()).toBe(true);
    expect(useUIStore().assistantDrawerOpen).toBe(true);
    expect(store.openChat).not.toHaveBeenCalled();
    expect(store.loadChats).not.toHaveBeenCalled();

    await wrapper.get('[aria-label="Close assistant"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/?tab=alerts#active");
    expect(useUIStore().assistantDrawerOpen).toBe(false);
    wrapper.unmount();
  });

  it("closes when it was opened without an assistant route query", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({
      history: createMemoryHistory(),
      routes,
    });
    await router.push("/");
    await router.isReady();

    const wrapper = mount(AssistantDrawer, {
      global: { plugins: [pinia, router] },
    });
    const uiStore = useUIStore();
    uiStore.openAssistantDrawer();
    await wrapper.vm.$nextTick();

    await wrapper.get('[aria-label="Close assistant"]').trigger("click");
    await flushPromises();

    expect(uiStore.assistantDrawerOpen).toBe(false);
    expect(router.currentRoute.value.query.assistant).toBeUndefined();
    wrapper.unmount();
  });

  it("opens the chat list while an assistant request is pending", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({
      history: createMemoryHistory(),
      routes,
    });
    await router.push("/");
    await router.isReady();

    const wrapper = mount(AssistantDrawer, {
      global: { plugins: [pinia, router] },
    });
    const assistantStore = useAssistantStore();
    const uiStore = useUIStore();
    assistantStore.pending = true;
    assistantStore.conversationID = "pending-chat";
    assistantStore.pushMessage("user", "Check the cluster");
    assistantStore.loadChats = vi.fn(async () => undefined);
    uiStore.openAssistantDrawer();
    await wrapper.vm.$nextTick();

    const backButton = wrapper.get<HTMLButtonElement>('[aria-label="Back to chats"]');
    expect(backButton.element.disabled).toBe(false);
    await backButton.trigger("click");
    await flushPromises();

    expect(router.currentRoute.value.query.assistant).toBe("chats");
    expect(assistantStore.historyOpen).toBe(true);
    expect(assistantStore.loadChats).toHaveBeenCalledOnce();

    await router.push("/?assistant=pending-chat");
    await flushPromises();

    expect(wrapper.find(".assistant-history").exists()).toBe(false);
    expect(wrapper.text()).toContain("Check the cluster");
    wrapper.unmount();
  });

  it("keeps the history draft and deduplicates a retry after a transport failure", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({
      history: createMemoryHistory(),
      routes,
    });
    await router.push("/?assistant=chats&stack=demo");
    await router.isReady();

    const assistantStore = useAssistantStore();
    assistantStore.conversationID = "existing";
    assistantStore.loadChats = vi.fn(async () => undefined);
    let failRequest!: (reason: Error) => void;
    const request = vi.spyOn(assistantStore, "requestAssistant")
      .mockImplementationOnce(() => new Promise((_, reject) => { failRequest = reject; }))
      .mockResolvedValueOnce({
        status: "completed",
        conversation_id: "created",
        request_id: "request-id",
        read_only: false,
        answer: "Assistant answer",
      });

    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    const form = wrapper.get(".assistant-history-form");
    const draft = form.get("textarea");
    expect(form.find('button[type="submit"]').exists()).toBe(false);
    await draft.setValue(" \n ");
    expect(form.find('button[type="submit"]').exists()).toBe(false);
    await draft.setValue("First message\nSecond line");
    await form.trigger("submit");
    await form.trigger("submit");

    expect(request).toHaveBeenCalledOnce();
    expect(request.mock.calls[0][0]).toMatchObject({
      message: "First message\nSecond line",
      request_id: expect.any(String),
    });
    expect(request.mock.calls[0][0]).not.toHaveProperty("conversation_id");
    failRequest(new Error("Connection lost"));
    await flushPromises();

    expect(draft.element.value).toBe("First message\nSecond line");
    expect(form.get('[role="alert"]').text()).toContain("Connection lost");
    expect(assistantStore.conversationID).toBe("existing");
    expect(router.currentRoute.value.query.assistant).toBe("chats");

    await form.trigger("submit");
    await flushPromises();

    expect(request.mock.calls[1][0]).toEqual(request.mock.calls[0][0]);
    expect(router.currentRoute.value.query).toEqual({ assistant: "created", stack: "demo" });
    expect(wrapper.text()).toContain("Assistant answer");
    expect(assistantStore.historyOpen).toBe(false);
    wrapper.unmount();
  });

  it.each(["chats", "new"])("opens a saved conversation from %s before the reply arrives", async (from) => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const store = useAssistantStore();
    store.loadChats = vi.fn(async () => undefined);
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    await router.push(`/?assistant=${from}&stack=demo`);

    let finish!: (response: AssistantChatResponse) => void;
    const request = vi.spyOn(store, "requestAssistant")
      .mockResolvedValueOnce({
        status: "in_progress",
        conversation_id: "created",
        request_id: "request-id",
        read_only: false,
        progress: "Routing request",
        poll_after_ms: 1,
      })
      .mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    const form = wrapper.get(from === "chats" ? ".assistant-history-form" : ".assistant-chat-form");
    await form.get("textarea").setValue("Check the cluster");
    await form.trigger("submit");
    await flushPromises();

    expect(router.currentRoute.value.query).toEqual({ assistant: "created", stack: "demo" });
    expect(store.pending).toBe(true);
    expect(wrapper.get(".assistant-chat-message-user").text()).toBe("Check the cluster");
    expect(wrapper.text()).toContain("Routing request");
    expect(wrapper.find(".assistant-chat-message-assistant").exists()).toBe(false);
    expect(request.mock.calls[0][0].wait_timeout_ms).toBe(1);

    await vi.waitFor(() => expect(request).toHaveBeenCalledTimes(2));
    expect(request.mock.calls[1][0]).toEqual({
      conversation_id: "created",
      request_id: "request-id",
      wait_timeout_ms: 750,
    });
    finish({ status: "completed", conversation_id: "created", request_id: "request-id", read_only: false, answer: "Healthy" });
    await flushPromises();

    expect(store.pending).toBe(false);
    expect(wrapper.findAll(".assistant-chat-message-user")).toHaveLength(1);
    expect(wrapper.get(".assistant-chat-message-assistant").text()).toContain("Healthy");
    wrapper.unmount();
  });

  it("keeps the chat selected while a first message from the list is being accepted", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const chat = savedChat();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [chat] });
    let accept!: (result: AssistantChatResponse) => void;
    const request = vi.spyOn(assistantApi, "sendAssistantChat").mockImplementationOnce(
      () => new Promise((resolve) => { accept = resolve; }),
    );
    await router.push({ query: { assistant: chat.id } });
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    await wrapper.get('[aria-label="Back to chats"]').trigger("click");
    await flushPromises();
    const form = wrapper.get(".assistant-history-form");
    await form.get("textarea").setValue("Another question");
    await form.trigger("submit");
    await wrapper.get('button[title="Check the cluster"]').trigger("click");
    await flushPromises();

    accept({ status: "in_progress", conversation_id: "new-id", request_id: "new-request", read_only: false });
    await flushPromises();
    expect(router.currentRoute.value.query.assistant).toBe(chat.id);
    expect(wrapper.get(".assistant-chat-message-user").text()).toBe("Check the cluster");
    expect(wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea").element.disabled).toBe(false);
    expect(request).toHaveBeenCalledOnce();
    wrapper.unmount();
  });

  it("shows the restricted tool mode while keeping the chat composer available", async () => {
    const chat = { ...savedChat(), read_only: true };
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [chat] });
    const send = vi.spyOn(assistantApi, "sendAssistantChat");

    const { wrapper } = await mountDrawer(`/?assistant=${chat.id}`);

    expect(wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea").element.disabled).toBe(false);
    expect(wrapper.get(".assistant-read-only-notice").text()).toBe("Writable assistant tools are disabled in this chat.");
    expect(wrapper.find('[aria-label="Read-only tools"]').exists()).toBe(true);
    expect(send).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("keeps the read-only notice when polling returns an error without a mode", async () => {
    const chat = { ...savedChat({ request_id: "lost-request", activity: [] }), read_only: true };
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [chat] });
    vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "failed", request_id: "lost-request", conversation_id: chat.id, error_message: "Unknown request",
    });

    const { wrapper } = await mountDrawer(`/?assistant=${chat.id}`);

    expect(wrapper.text()).toContain("Unknown request");
    expect(wrapper.find(".assistant-read-only-notice").exists()).toBe(true);
    wrapper.unmount();
  });

  it.each([
    "/", "/services/prod/api?assistant=chat-1", "/services/prod/api?assistant=new",
  ])("opens an explanation from %s without the background context", async (path) => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    await router.push(path);
    const overview = useOverviewStore();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(savedChat());
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    let finish!: (response: AssistantChatResponse) => void;
    const send = vi.spyOn(assistantApi, "sendAssistantChat")
      .mockResolvedValueOnce({
        status: "in_progress", conversation_id: "explanation", request_id: "request", read_only: false, poll_after_ms: 1,
      })
      .mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    const wrapper = mount({
      components: { AssistantDrawer, CommitDetailsModal },
      template: "<AssistantDrawer /><CommitDetailsModal />",
    }, { attachTo: document.body, global: { plugins: [pinia, router] } });
    await flushPromises();
    if (path.includes("assistant")) useUIStore().toggleAssistantPinned();
    const commit = "abc1234567890123456789012345678901234567";
    overview.commitDetailsData = { full_hash: commit, author: "Developer", date: "2026-11-21T00:00:00Z", message: "Update", changed_files: [] };
    overview.commitDetailsModalOpen = true;
    await flushPromises();
    await wrapper.get('[aria-label="Explain commit"]').trigger("click");
    await flushPromises();

    expect(router.currentRoute.value.query.assistant).toBe("explanation");
    expect(send.mock.calls[0][0].conversation_id).toBeUndefined();
    expect(send.mock.calls[0][0].context).toEqual([{ type: "commit", params: { commit } }]);
    expect(send.mock.calls[0][0].message).not.toContain(commit);
    const chip = ".assistant-chat-form .assistant-context-chip";
    expect(wrapper.find(chip).exists()).toBe(false);
    expect(wrapper.get(".assistant-chat-message-user .assistant-context-chip").text()).toBe("Commit " + commit);
    await vi.waitFor(() => expect(send).toHaveBeenCalledTimes(2));
    finish({
      status: "completed", conversation_id: "explanation", request_id: "request", read_only: false, answer: "Explanation",
    });
    await flushPromises();
    expect(wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea").element.disabled).toBe(false);
    expect(wrapper.find(chip).exists()).toBe(false);
    await router.push("/services/prod/worker?assistant=explanation");
    await flushPromises();
    expect(wrapper.find(chip).exists()).toBe(false);
    wrapper.unmount();
  });

  it.each([false, true])("reconciles a conflicting send when the other request is still running: %s", async (running) => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const chat = savedChat();
    chat.messages.push({ role: "assistant", content: "Original answer", sequence: 1 });
    const current = { ...chat, messages: [...chat.messages, { role: "user" as const, content: "Other tab's question", sequence: 2 }],
      active_request: running ? { request_id: "other" } : undefined };
    if (!running) current.messages.push({ role: "assistant", content: "Saved reply", sequence: 3 });
    const get = vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValueOnce(chat).mockResolvedValueOnce(current);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [chat] });
    const send = vi.spyOn(assistantApi, "sendAssistantChat")
      .mockResolvedValueOnce({
        status: "failed", conversation_id: chat.id, request_id: "declined", read_only: false, error_message: "Chat is busy",
      })
      .mockResolvedValueOnce({
        status: "completed", conversation_id: chat.id, request_id: "other", read_only: false, answer: "Saved reply",
      });
    await router.push({ query: { assistant: chat.id } });
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    const form = wrapper.get(".assistant-chat-form");
    await form.get("textarea").setValue("Declined question");
    await form.trigger("submit");
    await flushPromises();

    expect(get).toHaveBeenCalledTimes(2);
    expect(wrapper.text()).not.toContain("Declined question");
    expect(wrapper.text()).toContain("Chat is busy");
    expect(wrapper.text()).toContain("Other tab's question");
    expect(wrapper.text()).toContain("Saved reply");
    expect(send).toHaveBeenCalledTimes(running ? 2 : 1);
    if (running) expect(send.mock.calls[1][0]).toMatchObject({ request_id: "other", conversation_id: chat.id });
    wrapper.unmount();
  });

  it("filters loaded history titles and preserves the draft when closing search", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({
      history: createMemoryHistory(),
      routes,
    });
    await router.push("/?assistant=chats");
    await router.isReady();

    const assistantStore = useAssistantStore();
    const date = new Date().toISOString();
    assistantStore.chats = [
      { id: "first", title: "Inspect proxy", created_at: date, updated_at: date, unread: false, read_only: false, incident_investigation: false },
      { id: "second", title: "Check worker nodes", created_at: date, updated_at: date, unread: false, read_only: false, incident_investigation: false },
    ];
    assistantStore.loadChats = vi.fn(async () => undefined);
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    await wrapper.get(".assistant-history-form textarea").setValue("Keep this draft");
    await wrapper.get('button[aria-label="Search chats"]').trigger("click");
    await wrapper.get('input[type="search"]').setValue(" PROXY ");

    expect(wrapper.find(".assistant-history-form").exists()).toBe(false);
    expect(wrapper.findAll(".assistant-history-title").map((item) => item.text())).toEqual(["Inspect proxy"]);
    await wrapper.get('button[aria-label="Clear search"]').trigger("click");
    expect(wrapper.findAll(".assistant-history-title")).toHaveLength(2);
    await wrapper.get('input[type="search"]').trigger("keydown", { key: "Escape" });

    expect(wrapper.find('input[type="search"]').exists()).toBe(false);
    expect(wrapper.get<HTMLTextAreaElement>(".assistant-history-form textarea").element.value).toBe("Keep this draft");
    expect(assistantStore.loadChats).toHaveBeenCalledOnce();
    wrapper.unmount();
  });

  it("updates search and the history composer during text composition", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/", component: { template: "<div />" } }] });
    await router.push("/?assistant=chats");
    await router.isReady();
    const assistantStore = useAssistantStore();
    const date = new Date().toISOString();
    assistantStore.chats = [
      { id: "first", title: "Inspect proxy", created_at: date, updated_at: date, unread: false, read_only: false, incident_investigation: false },
      { id: "second", title: "Check nodes", created_at: date, updated_at: date, unread: false, read_only: false, incident_investigation: false },
    ];
    assistantStore.loadChats = vi.fn(async () => undefined);
    vi.spyOn(assistantStore, "requestAssistant");
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();

    const draft = wrapper.get<HTMLTextAreaElement>(".assistant-history-form textarea");
    await draft.trigger("compositionstart");
    draft.element.value = "Hello";
    await draft.trigger("input", { isComposing: true });
    expect(wrapper.find('.assistant-history-form button[type="submit"]').exists()).toBe(true);
    const enter = new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
    draft.element.dispatchEvent(enter);
    expect(enter.defaultPrevented).toBe(false);
    expect(assistantStore.requestAssistant).not.toHaveBeenCalled();

    await wrapper.get('button[aria-label="Search chats"]').trigger("click");
    const search = wrapper.get<HTMLInputElement>('input[type="search"]');
    await search.trigger("compositionstart");
    search.element.value = "proxy";
    await search.trigger("input", { isComposing: true });
    expect(wrapper.findAll(".assistant-history-title").map((item) => item.text())).toEqual(["Inspect proxy"]);
    wrapper.unmount();
  });

  it("does not send the chat composer on Enter and submits with the button", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/", component: { template: "<div />" } }] });
    await router.push("/?assistant=new");
    await router.isReady();
    const assistantStore = useAssistantStore();
    const sendMessage = vi.spyOn(assistantStore, "sendMessage").mockResolvedValue();
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("unavailable")));
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();

    const input = wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea");
    await input.trigger("compositionstart");
    input.element.value = "Hello";
    await input.trigger("input", { isComposing: true });
    expect(wrapper.find("#assistant-chat-send").exists()).toBe(true);
    await input.trigger("keydown", { key: "Enter", isComposing: true });
    expect(sendMessage).not.toHaveBeenCalled();
    await input.trigger("compositionend");
    const enter = new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true });
    input.element.dispatchEvent(enter);
    expect(enter.defaultPrevented).toBe(false);
    expect(sendMessage).not.toHaveBeenCalled();
    await wrapper.get(".assistant-chat-form").trigger("submit");
    expect(sendMessage).toHaveBeenCalledWith("Hello", []);
    wrapper.unmount();
  });

  it.each([
    { locale: "en", heading: "How can I help?", newChat: "New chat", title: "API-provided title" },
    { locale: "ru", heading: "Чем помочь?", newChat: "Новый чат", title: "Заголовок из API" },
  ] as const)("displays the API title and sends the exact prompt in $locale", async ({ locale, heading, newChat, title }) => {
    i18n.global.locale.value = locale;
    const prompt = "  API-provided prompt\nwith exact context.  ";
    const fetchMock = vi.fn(async (path: string, _request?: RequestInit) => {
      const payload = path === "/api/assistant/suggestions"
        ? { suggestions: [{ id: "from-api", title, prompt }] }
        : path === "/api/v1/assistant/chat"
          ? { status: "completed", conversation_id: "chat-1", request_id: "turn-1", read_only: false, answer: "Done" }
          : { chats: [] };
      return new Response(JSON.stringify(payload), {
        status: 200, headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const pinia = createPinia();
    const router = createRouter({ history: createMemoryHistory(), routes });
    await router.push("/?assistant=new");

    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();

    expect(fetchMock).toHaveBeenCalledWith("/api/assistant/suggestions", undefined);
    expect(wrapper.get(".assistant-empty-state strong").text()).toBe(heading);
    expect(wrapper.get(".assistant-suggestion").text()).toBe(title);
    await wrapper.get(".assistant-suggestion").trigger("click");
    await flushPromises();

    const request = fetchMock.mock.calls.find(([path]) => path === "/api/v1/assistant/chat")?.[1];
    expect(JSON.parse(request?.body as string).message).toBe(prompt);
    expect(wrapper.find(".assistant-suggestions").exists()).toBe(false);

    await wrapper.get(`[aria-label="${newChat}"]`).trigger("click");
    await flushPromises();

    expect(wrapper.get(".assistant-suggestion").text()).toBe(title);
    wrapper.unmount();
  });

  it("localizes Pinia request errors while preserving the error detail", async () => {
    i18n.global.locale.value = "ru";
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    vi.spyOn(assistantApi, "sendAssistantChat").mockRejectedValue(new Error("upstream unavailable"));
    const { wrapper, store } = await mountDrawer("/?assistant=new");

    await store.sendMessage("Inspect the cluster");
    expect(wrapper.get(".assistant-chat-message-system").text()).toBe("Ошибка ассистента: upstream unavailable");
    wrapper.unmount();
  });

  it("does not fetch or show suggestions for an existing conversation", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({
      history: createMemoryHistory(),
      routes,
    });
    await router.push("/?assistant=conversation-1");
    await router.isReady();
    const assistantStore = useAssistantStore();
    vi.spyOn(assistantStore, "openChat").mockImplementation(async (conversationID) => {
      assistantStore.conversationID = conversationID;
      assistantStore.messages = [{ role: "user", text: "Existing message" }];
      assistantStore.historyOpen = false;
    });

    const wrapper = mount(AssistantDrawer, {
      global: { plugins: [pinia, router] },
    });
    await flushPromises();

    expect(fetchMock).not.toHaveBeenCalled();
    expect(wrapper.find(".assistant-suggestions").exists()).toBe(false);
    expect(wrapper.text()).toContain("Existing message");
    wrapper.unmount();
  });

  it("renders persisted response options and submits the exact selected value", async () => {
    const chat = savedChat();
    chat.messages.push({
      role: "assistant",
      content: "Multiple services found. Specify the target.",
      sequence: 1,
      selection: {
        options: [
          {
            label: "infra-prometheus",
            description: "infra-monitoring",
            value: "infra-monitoring/infra-prometheus",
          },
          {
            label: "infra-prometheus-pushgateway",
            description: "infra-monitoring",
            value: "infra-monitoring/infra-prometheus-pushgateway",
          },
        ],
      },
    });
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [chat] });
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed",
      conversation_id: chat.id,
      request_id: "selection-request",
      read_only: false,
      answer: "Restart infra-prometheus-pushgateway?",
      answer_sequence: 3,
    });

    const { wrapper } = await mountDrawer(`/?assistant=${chat.id}`);
    const options = wrapper.findAll(".assistant-selection-option");
    expect(options).toHaveLength(2);
    expect(options[0].text()).toContain("infra-prometheus");
    expect(options[0].text()).toContain("infra-monitoring");

    await options[1].trigger("click");
    await flushPromises();

    expect(send).toHaveBeenCalledWith(expect.objectContaining({
      conversation_id: chat.id,
      message: "infra-monitoring/infra-prometheus-pushgateway",
    }));
    expect(wrapper.findAll(".assistant-chat-message-user").at(-1)?.text()).toBe(
      "infra-monitoring/infra-prometheus-pushgateway",
    );
    const renderedOptions = wrapper.findAll(".assistant-selection-option");
    expect(renderedOptions.every((option) => option.attributes("disabled") !== undefined)).toBe(true);
    wrapper.unmount();
  });

  it("keeps normal chat submission working when suggestions fail", async () => {
    const fetchMock = vi.fn().mockRejectedValue(new Error("suggestions unavailable"));
    vi.stubGlobal("fetch", fetchMock);
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({
      history: createMemoryHistory(),
      routes,
    });
    await router.push("/?assistant=new");
    await router.isReady();
    const assistantStore = useAssistantStore();
    const sendMessage = vi.spyOn(assistantStore, "sendMessage").mockImplementation(async (message) => {
      assistantStore.pushMessage("user", message);
    });

    const wrapper = mount(AssistantDrawer, {
      global: { plugins: [pinia, router] },
    });
    await flushPromises();

    expect(wrapper.find(".assistant-suggestions").exists()).toBe(false);
    expect(wrapper.find("#assistant-chat-send").exists()).toBe(false);
    await wrapper.get("textarea").setValue("Show cluster services");
    expect(wrapper.find("#assistant-chat-send").exists()).toBe(true);
    await wrapper.get("form").trigger("submit");
    await flushPromises();

    expect(sendMessage).toHaveBeenCalledWith("Show cluster services", []);
    expect(wrapper.find("#assistant-chat-send").exists()).toBe(false);
    expect(wrapper.text()).toContain("Show cluster services");
    expect(fetchMock).toHaveBeenCalledOnce();
    wrapper.unmount();
  });

  it.each(["new", "existing", "resumed"])("keeps tool activity on generation failure (%s chat)", async (mode) => {
    const chat = savedChat(mode === "resumed" ? { request_id: "request" } : undefined);
    const get = vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [chat] });
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "failed", request_id: "request", conversation_id: chat.id, error_message: "Generation failed",
      activity: [activityItem(), activityItem({ id: "2", title: "Getting logs", status: "failed" })],
    });

    const { wrapper, store } = await mountDrawer(`/?assistant=${mode === "new" ? "new" : chat.id}`);
    if (mode !== "resumed") {
      await store.sendMessage("Check the cluster");
      await flushPromises();
    }

    if (mode === "existing") expect(get).toHaveBeenCalledTimes(2);
    expect(store.pending).toBe(false);
    expect(store.activity).toEqual([]);
    expect(wrapper.findAll(".assistant-activity-live")).toHaveLength(0);
    const notice = wrapper.get(".assistant-chat-message-system");
    expect(notice.text()).toContain("Generation failed");
    const rows = notice.findAll(".assistant-activity-row");
    expect(rows).toHaveLength(2);
    expect(rows[0].text()).toContain("Searching alerts");
    expect(rows[1].text()).toContain("Getting logs");
    expect(rows[1].get(".sr-only").text()).toBe("Failed");
    wrapper.unmount();
  });

  it("keeps live argument disclosure across polls and uses the final snapshot in history", async () => {
    vi.useFakeTimers();
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const store = useAssistantStore();
    const live = activityItem({ status: "in_progress", duration_ms: undefined });
    const completed = activityItem({ duration_ms: 0 });
    const restored = savedChat({ request_id: "request-id", activity: [live] });
    const get = vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValueOnce(restored);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    const polls: Array<(response: AssistantChatResponse) => void> = [];
    vi.spyOn(store, "requestAssistant").mockImplementation(() =>
      new Promise((resolve) => { polls.push(resolve); }),
    );
    await router.push("/?assistant=chat-1");
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();

    const inProgress = { status: "in_progress", conversation_id: "chat-1", request_id: "request-id", poll_after_ms: 100 } as const;
    const details = wrapper.get<HTMLDetailsElement>(".assistant-activity-details");
    details.element.open = true;
    const row = () => wrapper.get(".assistant-activity-row");
    await row().trigger("click");
    expect(row().attributes("aria-expanded")).toBe("true");
    expect(wrapper.get(".assistant-activity-arguments").text()).toBe('alert_list(status="open", limit=10)');
    expect(row().text()).toContain("In progress");

    polls[0]({ ...inProgress, activity: [completed], progress: "Generating response" });
    await flushPromises();
    expect(wrapper.findAll(".assistant-activity-row")).toHaveLength(1);
    expect(details.element.open).toBe(true);
    expect(row().attributes("aria-expanded")).toBe("true");
    expect(row().text()).toContain("Completed");
    expect(row().text()).toContain("0 ms");
    await row().trigger("click");
    expect(row().attributes("aria-expanded")).toBe("false");

    await vi.advanceTimersByTimeAsync(100);
    polls[1]({ ...inProgress, activity: [] });
    await flushPromises();
    expect(wrapper.find(".assistant-activity-details").exists()).toBe(false);

    await vi.advanceTimersByTimeAsync(100);
    polls[2]({ ...inProgress, status: "completed", answer: "Healthy", answer_sequence: 1, activity: [completed] });
    await flushPromises();
    expect(wrapper.get<HTMLDetailsElement>(".assistant-activity-details").element.open).toBe(false);
    expect(wrapper.get(".assistant-chat-message-assistant").text()).toContain("Healthy");

    get.mockResolvedValue({
      ...restored, active_request: undefined,
      messages: [...restored.messages, { role: "assistant", content: "Healthy", sequence: 1, activity: [completed] }],
    });
    await router.push("/");
    await router.push("/?assistant=chat-1");
    await flushPromises();
    expect(wrapper.get<HTMLDetailsElement>(".assistant-activity-details").element.open).toBe(false);
    expect(wrapper.findAll(".assistant-activity-row")).toHaveLength(1);
    wrapper.unmount();
  });

  it("resumes a running reply when the chat is reopened", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const store = useAssistantStore();
    store.loadChats = vi.fn(async () => undefined);
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(savedChat({
      request_id: "request-id",
      progress: "Routing request",
    }));
    let finish!: (response: AssistantChatResponse) => void;
    const request = vi.spyOn(store, "requestAssistant")
      .mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    await router.push("/?assistant=chat-1");

    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();

    expect(store.pending).toBe(true);
    expect(wrapper.text()).toContain("Routing request");
    expect(wrapper.text()).not.toContain("No reply received");
    expect(request).toHaveBeenCalledWith({ conversation_id: "chat-1", request_id: "request-id", wait_timeout_ms: 750 });

    finish({
      status: "completed", conversation_id: "chat-1", request_id: "request-id", read_only: false, answer: "Healthy",
    });
    await flushPromises();

    expect(store.pending).toBe(false);
    expect(wrapper.findAll(".assistant-chat-message-user")).toHaveLength(1);
    expect(wrapper.get(".assistant-chat-message-assistant").text()).toContain("Healthy");
    wrapper.unmount();
  });

  it.each([
    {
      name: "the last question",
      messages: [{ role: "user" as const, content: "Check the cluster", sequence: 0 }],
    },
    {
      name: "a question followed by another exchange",
      messages: [
        { role: "user" as const, content: "Check the cluster", sequence: 0 },
        { role: "user" as const, content: "List services", sequence: 1 },
        { role: "assistant" as const, content: "api, worker", sequence: 2 },
      ],
    },
  ])("marks $name that has no reply and no running request", async ({ messages }) => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const store = useAssistantStore();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue({ ...savedChat(), messages });
    const request = vi.spyOn(store, "requestAssistant");
    await router.push("/?assistant=chat-1");

    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();

    expect(store.pending).toBe(false);
    expect(request).not.toHaveBeenCalled();
    const hints = wrapper.findAll(".assistant-chat-message-system");
    expect(hints).toHaveLength(1);
    expect(hints[0].text()).toBe("No reply received. Send your message again.");
    expect(hints[0].element.previousElementSibling?.textContent).toContain("Check the cluster");
    wrapper.unmount();
  });

  it("keeps the selected chat when an earlier chat finishes loading later", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const store = useAssistantStore();
    store.loadChats = vi.fn(async () => undefined);
    let loadFirst!: (chat: AssistantChatHistory) => void;
    vi.spyOn(assistantApi, "getAssistantChat").mockImplementation((conversationID) => {
      if (conversationID === "chat-a") {
        return new Promise((resolve) => { loadFirst = resolve; });
      }
      return Promise.resolve({
        ...savedChat(),
        id: "chat-b",
        messages: [{ role: "user", content: "Question B", sequence: 0 }, { role: "assistant", content: "Answer B", sequence: 1 }],
      });
    });
    const request = vi.spyOn(store, "requestAssistant");
    await router.push("/?assistant=chat-a");

    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    await router.push("/?assistant=chat-b");
    await flushPromises();
    loadFirst({
      ...savedChat({ request_id: "request-a", progress: "Routing request" }),
      id: "chat-a",
      messages: [{ role: "user", content: "Question A", sequence: 0 }],
    });
    await flushPromises();

    expect(router.currentRoute.value.query.assistant).toBe("chat-b");
    expect(store.conversationID).toBe("chat-b");
    expect(store.pending).toBe(false);
    expect(request).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain("Question B");
    expect(wrapper.text()).not.toContain("Question A");
    wrapper.unmount();
  });

  it("sends to the cached chat when returning to it during another history load", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const store = useAssistantStore();
    const router = createRouter({ history: createMemoryHistory(), routes });
    const first = savedChat();
    const second = { ...first, id: "chat-2", title: "Second chat" };
    store.loadChats = vi.fn(async () => { store.chats = [first, second]; });
    let loadSecond!: (chat: AssistantChatHistory) => void;
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValueOnce(first)
      .mockImplementationOnce(() => new Promise((resolve) => { loadSecond = resolve; }));
    const request = vi.spyOn(store, "requestAssistant").mockResolvedValue({
      status: "completed", conversation_id: first.id, request_id: "request", read_only: false, answer: "Healthy",
    });
    await router.push({ query: { assistant: first.id } });
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    await wrapper.get('[aria-label="Back to chats"]').trigger("click");
    await flushPromises();
    await wrapper.get('button[title="Second chat"]').trigger("click");
    await flushPromises();
    await wrapper.get('button[title="Check the cluster"]').trigger("click");
    await flushPromises();

    loadSecond(second);
    await flushPromises();
    expect(router.currentRoute.value.query.assistant).toBe(first.id);
    expect(store.conversationID).toBe(first.id);
    const form = wrapper.get(".assistant-chat-form");
    await form.get("textarea").setValue("Continue");
    await form.trigger("submit");
    expect(request).toHaveBeenCalledWith(expect.objectContaining({ conversation_id: first.id, message: "Continue" }));
    await flushPromises();
    wrapper.unmount();
  });

  it.each([
    ["en", "Stop generating", "Generation stopped."],
    ["ru", "Остановить генерацию", "Генерация остановлена."],
  ] as const)("stops a resumed reply and keeps the draft (%s)", async (locale, label, notice) => {
    i18n.global.locale.value = locale;
    const pinia = createPinia();
    setActivePinia(pinia);
    const store = useAssistantStore();
    const router = createRouter({ history: createMemoryHistory(), routes });
    const chat = savedChat({ request_id: "running", cancellable: true });
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    const stop = vi.spyOn(assistantApi, "cancelAssistantChat").mockResolvedValue();
    store.loadChats = vi.fn(async () => undefined);
    let finish!: (response: AssistantChatResponse) => void;
    const request = vi.spyOn(store, "requestAssistant").mockImplementationOnce(
      () => new Promise((resolve) => { finish = resolve; }),
    );
    await router.push({ query: { assistant: chat.id } });
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    const form = wrapper.get(".assistant-chat-form");
    const input = form.get("textarea");
    expect(input.element.disabled).toBe(false);
    await input.setValue("Follow up");
    await form.trigger("submit");
    expect(request).toHaveBeenCalledTimes(1);
    const button = form.get("#assistant-chat-stop");
    expect(button.attributes("aria-label")).toBe(label);
    await button.trigger("click");
    await button.trigger("click");
    expect(stop).toHaveBeenCalledExactlyOnceWith(chat.id, "running");
    expect(store.pending).toBe(true);
    finish({
      status: "cancelled", request_id: "running", conversation_id: chat.id,
      activity: [activityItem({ status: "cancelled" })],
    });
    await flushPromises();
    expect(wrapper.text()).toContain(notice);
    const activity = wrapper.get(".assistant-chat-message-system .assistant-activity-details");
    expect(activity.attributes()).not.toHaveProperty("open");
    expect(activity.get(".assistant-activity-row .sr-only").text()).toBe(locale === "en" ? "Cancelled" : "Отменено");
    expect(input.element.value).toBe("Follow up");
    expect(form.find("#assistant-chat-stop").exists()).toBe(false);
    expect(form.find("#assistant-chat-send").exists()).toBe(true);
    expect(store.pending).toBe(false);
    wrapper.unmount();
  });

  it("enables the composer for a direct link only after that chat loads", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const store = useAssistantStore();
    const router = createRouter({ history: createMemoryHistory(), routes });
    const chat = savedChat();
    let finishLoad!: (result: AssistantChatHistory) => void;
    vi.spyOn(assistantApi, "getAssistantChat").mockImplementationOnce(
      () => new Promise((resolve) => { finishLoad = resolve; }),
    );
    store.loadChats = vi.fn(async () => undefined);
    const request = vi.spyOn(store, "requestAssistant").mockResolvedValue({
      status: "completed", conversation_id: chat.id, request_id: "request", read_only: false, answer: "Healthy",
    });
    await router.push({ query: { assistant: chat.id } });
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    const form = wrapper.get(".assistant-chat-form");
    const input = form.get("textarea");
    expect(input.element.disabled).toBe(true);
    await input.setValue("Continue");
    await form.trigger("submit");
    expect(request).not.toHaveBeenCalled();

    finishLoad(chat);
    await flushPromises();
    expect(input.element.disabled).toBe(false);
    await input.setValue("Continue");
    await form.trigger("submit");
    expect(request).toHaveBeenCalledWith(expect.objectContaining({ conversation_id: chat.id, message: "Continue" }));
    await flushPromises();
    wrapper.unmount();
  });

  it("starts a separate chat when Back returns to new during a running reply", async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const store = useAssistantStore();
    const chat = savedChat({ request_id: "running" });
    store.loadChats = vi.fn(async () => { store.chats = [chat]; });
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    let finish!: (response: AssistantChatResponse) => void;
    const request = vi.spyOn(store, "requestAssistant")
      .mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }))
      .mockResolvedValueOnce({
        status: "completed", conversation_id: "separate", request_id: "second", read_only: false, answer: "New answer",
        activity: [activityItem({ title: "New activity" })],
      });
    await router.push("/?assistant=new");
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    await wrapper.get('[aria-label="Back to chats"]').trigger("click");
    await flushPromises();
    await wrapper.get('button[title="Check the cluster"]').trigger("click");
    await flushPromises();
    expect(store.pending).toBe(true);

    router.go(-2);
    await vi.waitFor(() => expect(router.currentRoute.value.query.assistant).toBe("new"));
    expect(store.pending).toBe(false);
    const form = wrapper.get(".assistant-chat-form");
    await form.get("textarea").setValue("New question");
    await form.trigger("submit");
    await flushPromises();
    expect(request.mock.calls[1][0].conversation_id).toBeUndefined();
    finish({
      status: "completed", conversation_id: chat.id, request_id: "running", read_only: false, answer: "Old answer",
      activity: [activityItem({ title: "Old activity" })],
    });
    await flushPromises();
    expect(router.currentRoute.value.query.assistant).toBe("separate");
    expect(wrapper.get(".assistant-chat-message-assistant").text()).toContain("New answer");
    expect(wrapper.text()).not.toContain("Old answer");
    expect(wrapper.get(".assistant-activity-row").text()).toContain("New activity");
    expect(wrapper.text()).not.toContain("Old activity");
    wrapper.unmount();
  });

  it.each(["completed", "running"])("reloads a %s reply after polling lost its connection", async (status) => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const router = createRouter({ history: createMemoryHistory(), routes });
    const store = useAssistantStore();
    const running = savedChat({ request_id: "running" });
    const completed = savedChat();
    completed.messages.push({ role: "assistant", content: "Recovered answer", sequence: 1 });
    store.loadChats = vi.fn(async () => { store.chats = [running]; });
    let reload!: (chat: AssistantChatHistory) => void;
    const get = vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValueOnce(running)
      .mockImplementationOnce(() => new Promise((resolve) => { reload = resolve; }));
    const request = vi.spyOn(store, "requestAssistant").mockRejectedValueOnce(new TypeError("Connection lost"))
      .mockResolvedValueOnce({
        status: "completed", conversation_id: running.id, request_id: "running", read_only: false, answer: "Recovered answer",
      });
    await router.push({ query: { assistant: running.id } });
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    expect(wrapper.text()).toContain("Connection lost");

    await wrapper.get('[aria-label="Back to chats"]').trigger("click");
    await flushPromises();
    await wrapper.get('button[title="Check the cluster"]').trigger("click");
    await flushPromises();
    expect(get).toHaveBeenCalledTimes(2);
    expect(wrapper.get("textarea").element.readOnly).toBe(true);
    reload(status === "running" ? running : completed);
    await flushPromises();
    expect(request).toHaveBeenCalledTimes(status === "running" ? 2 : 1);
    expect(wrapper.get(".assistant-chat-message-assistant").text()).toContain("Recovered answer");
    expect(wrapper.text()).not.toContain("Connection lost");
    wrapper.unmount();
  });
});

function activityItem(overrides: Partial<AssistantActivity> = {}): AssistantActivity {
  return {
    id: "1",
    tool: "alert_list",
    title: "Searching alerts",
    arguments: { status: "open", limit: 10 },
    status: "completed",
    duration_ms: 2,
    ...overrides,
  };
}

function savedChat(activeRequest?: AssistantChatHistory["active_request"]): AssistantChatHistory {
  return {
    id: "chat-1",
    unread: false,
    read_only: false,
    incident_investigation: false,
    title: "Check the cluster",
    created_at: "2026-11-21T10:00:00Z",
    updated_at: "2026-11-21T10:00:00Z",
    messages: [{ role: "user", content: "Check the cluster", sequence: 0 }],
    active_request: activeRequest,
  };
}

function savedPostmortem(): AssistantPostmortem {
  return {
    id: "postmortem-1", source_chat_id: "chat-1", title: "API outage", summary: "Requests failed",
    resources: [{ stack: "prod", service: "api" }], impact: "Requests failed", timeline: [],
    root_cause: "Bad configuration", resolution: "Rolled back", corrective_actions: [],
    references: { alert_ids: [], deployment_ids: [] }, markdown: "## Summary\n\nRequests failed",
    created_at: "2026-12-02T09:10:00Z", updated_at: "2026-12-02T09:10:00Z",
  };
}

describe("Assistant navigation", () => {
  const target = {
    type: "cron_history", label: "Run history", url: "/realtime?cronHistory=1",
    stack: "prod", service: "backup", run_id: "run-42",
  } as const;

  it("opens a saved reply's exact run without sending a message or leaving the chat", async () => {
    i18n.global.locale.value = "ru";
    const chat = savedChat();
    chat.messages.push({ role: "assistant", content: "Принято", sequence: 1, navigation: [target] });
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    const send = vi.spyOn(assistantApi, "sendAssistantChat");
    const runs = vi.spyOn(cronApi, "fetchCronRuns").mockResolvedValue({
      next_cursor: "", schedule_gaps: [],
      runs: ["newer", "run-42"].map((id) => ({
        run_id: id, actor: "", trigger_source: "manual", status: "succeeded", reason: "",
        artifacts: [{ artifact_id: id, fields: { file: id === "newer" ? "other.sql" : "backup.sql" } }],
        artifacts_next_cursor: "",
      })),
    });
    const { wrapper, router } = await mountDrawer("/?assistant=chat-1");
    const button = wrapper.get<HTMLButtonElement>(".assistant-navigation button");
    expect(button.text()).toBe("История запусков");
    expect(wrapper.text()).not.toContain(target.run_id);
    expect(runs).not.toHaveBeenCalled();
    button.element.focus();
    await button.trigger("click");
    await flushPromises();
    expect(runs).toHaveBeenCalledExactlyOnceWith({ service_name: "prod_backup", stack_name: "prod", cursor: undefined });
    const drawer = document.querySelector<HTMLElement>(".app-drawer-panel")!;
    expect(drawer.textContent).toContain("backup.sql");
    expect(drawer.textContent).not.toContain("other.sql");
    drawer.querySelector<HTMLButtonElement>(".app-drawer-close")!.click();
    await flushPromises();
    expect(document.activeElement).toBe(button.element);
    expect(router.currentRoute.value.fullPath).toBe("/?assistant=chat-1");
    expect(send).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("renders a new standalone reply and reports a run absent from the current page", async () => {
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(savedChat());
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    const runs = vi.spyOn(cronApi, "fetchCronRuns").mockResolvedValue({
      runs: [{ run_id: "newer", actor: "", trigger_source: "manual", status: "running", reason: "",
        artifacts: [], artifacts_next_cursor: "" }],
      next_cursor: "", schedule_gaps: [],
    });
    const { wrapper, store } = await mountDrawer("/?assistant=chat-1");
    await store.finishAssistantMessage({
      status: "completed", conversation_id: "chat-1", request_id: "req", answer: "Accepted",
      navigation: [{ ...target, stack: undefined }],
    });
    const button = wrapper.get(".assistant-navigation button");
    expect(button.text()).toBe("Run history");
    await button.trigger("click");
    await flushPromises();
    expect(runs).toHaveBeenCalledWith({ service_name: "backup", stack_name: undefined, cursor: undefined });
    expect(document.querySelector(".app-drawer-panel")?.textContent).toContain("This run is not on the current page.");
    expect(document.querySelector(".cron-artifacts-row")).toBeNull();
    wrapper.unmount();
  });
});

describe("Assistant artifacts", () => {
  it("keeps chat and artifact links independent and restores message artifacts from history", async () => {
    const branch = "prod-api-enable-self-heal-with-a-very-long-descriptive-branch-name";
    const chat: AssistantChatHistory = {
      ...savedChat(),
      primary_artifact: { type: "pull_request", label: "PR #42", url: "https://example.com/pull/42" },
      messages: [
        { role: "user", content: "Enable self-heal", sequence: 0 },
        {
          role: "assistant",
          content: "Published the proposal.",
          sequence: 1,
          activity: [activityItem({ title: "Published Git branch" })],
          artifacts: [
            { type: "pull_request", label: "PR #42", url: "https://example.com/pull/42" },
            { type: "git_branch", label: branch },
          ],
        },
      ],
    };
    const listChats = vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [chat] });
    const getChat = vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    const clipboard = { writeText: vi.fn().mockResolvedValue(undefined) };
    vi.stubGlobal("navigator", { clipboard });
    vi.stubGlobal("isSecureContext", true);

    const { wrapper, router } = await mountDrawer("/?assistant=chats");
    const primaryLink = wrapper.get<HTMLAnchorElement>('.assistant-history-item .assistant-artifact-label');
    expect(primaryLink.text()).toBe("PR #42");
    expect(primaryLink.attributes("href")).toBe("https://example.com/pull/42");
    expect(primaryLink.attributes("target")).toBe("_blank");
    expect(wrapper.find(".assistant-history-item .assistant-artifacts-title").exists()).toBe(false);
    await primaryLink.trigger("click");
    expect(router.currentRoute.value.query.assistant).toBe("chats");
    expect(getChat).not.toHaveBeenCalled();

    await wrapper.get(".assistant-history-open").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query.assistant).toBe(chat.id);
    expect(getChat).toHaveBeenCalledOnce();
    expect(wrapper.findAll(".assistant-chat-message-assistant .assistant-artifact")).toHaveLength(2);
    expect(wrapper.get(".assistant-chat-message-assistant .assistant-artifacts-title").text()).toBe("Created");
    expect(wrapper.get(".assistant-chat-message-assistant .assistant-artifact-pull-request .assistant-artifact-type").text()).toBe("Pull request");
    expect(wrapper.get(".assistant-chat-message-assistant .assistant-artifact-git-branch .assistant-artifact-type").text()).toBe("Branch");
    expect(wrapper.get(".assistant-chat-message-assistant .assistant-artifact-git-branch").text()).toContain(branch);
    expect(wrapper.get(".assistant-activity-details").attributes()).not.toHaveProperty("open");

    await wrapper.get('.assistant-artifact-git-branch button[aria-label="Copy branch name"]').trigger("click");
    expect(clipboard.writeText).toHaveBeenCalledExactlyOnceWith(branch);
    expect(listChats).toHaveBeenCalled();
    wrapper.unmount();
  });

  it("opens the artifact catalog and keeps list/detail navigation in the drawer", async () => {
    const item = {
      id: "postmortem-1", type: "postmortem", label: "API outage", summary: "Requests failed", url: "",
      source_chat_id: "chat-1", source_chat_title: "API investigation", created_at: "2026-12-02T09:10:00Z",
    };
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    vi.spyOn(assistantApi, "listAssistantArtifacts").mockResolvedValue({ artifacts: [item] });
    vi.spyOn(assistantApi, "getAssistantPostmortem").mockResolvedValue(savedPostmortem());
    const sourceChat = savedChat();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(sourceChat);
    const { wrapper, router } = await mountDrawer("/?assistant=chats&tab=alerts#active");

    await wrapper.get('[aria-label="Artifacts"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/?assistant=artifacts&tab=alerts#active");
    expect(wrapper.get(".assistant-drawer-header h2").text()).toBe("Artifacts");
    expect(wrapper.text()).toContain("API outage");

    await wrapper.get('[aria-label="Open API outage"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ assistant: "artifacts", tab: "alerts", artifact: "postmortem-1" });
    expect(wrapper.get(".assistant-postmortem article h2").text()).toBe("API outage");
    await router.back();
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ assistant: "artifacts", tab: "alerts" });
    await router.forward();
    await flushPromises();
    expect(router.currentRoute.value.query.artifact).toBe("postmortem-1");

    await wrapper.get('[aria-label="Back from artifact"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ assistant: "artifacts", tab: "alerts" });
    expect(router.currentRoute.value.hash).toBe("#active");
    expect((document.activeElement as HTMLElement)?.dataset.assistantArtifactId).toBe("postmortem-1");

    await wrapper.get('[aria-label="Open API outage"]').trigger("click");
    await flushPromises();
    await wrapper.get(".assistant-postmortem-source").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ assistant: sourceChat.id, tab: "alerts" });
    expect(wrapper.text()).toContain("Check the cluster");
    wrapper.unmount();
  });

  it.each(["button", "browser"])("preserves the catalog page and focus when returning by %s", async (back) => {
    const item = {
      id: "postmortem-1", type: "postmortem", label: "API outage", summary: "Requests failed", url: "",
      source_chat_id: "chat-1", source_chat_title: "API investigation",
    };
    const list = vi.spyOn(assistantApi, "listAssistantArtifacts").mockImplementation(async (query) => query?.cursor
      ? { artifacts: [item] }
      : { artifacts: [{ ...item, id: "recent", label: "Recent outage" }], next_cursor: "older" });
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    vi.spyOn(assistantApi, "getAssistantPostmortem").mockResolvedValue(savedPostmortem());
    const { wrapper, router } = await mountDrawer("/?assistant=artifacts");

    await wrapper.findAll(".app-pagination button")[1].trigger("click");
    await flushPromises();
    expect(wrapper.get(".app-pagination").text()).toContain("Page 2");
    const catalog = wrapper.get<HTMLElement>(".assistant-artifact-list");
    catalog.element.scrollTop = 120;

    await wrapper.get('[aria-label="Open API outage"]').trigger("click");
    await flushPromises();
    expect(wrapper.get(".assistant-postmortem article h2").text()).toBe("API outage");
    expect(wrapper.find(".assistant-chat-form").exists()).toBe(false);
    expect(wrapper.get(".assistant-artifact-list").isVisible()).toBe(false);

    if (back === "browser") router.back();
    else await wrapper.get('[aria-label="Back from artifact"]').trigger("click");
    await flushPromises();

    expect(wrapper.get(".app-pagination").text()).toContain("Page 2");
    expect(wrapper.get(".assistant-artifact-list").isVisible()).toBe(true);
    expect(wrapper.get<HTMLElement>(".assistant-artifact-list").element.scrollTop).toBe(120);
    expect((document.activeElement as HTMLElement)?.dataset.assistantArtifactId).toBe(item.id);
    expect(list).toHaveBeenCalledTimes(2);

    await wrapper.findAll(".app-pagination button")[0].trigger("click");
    await flushPromises();
    expect(wrapper.get(".app-pagination").text()).toContain("Page 1");
    expect(list).toHaveBeenLastCalledWith({ limit: 20, cursor: undefined });

    await wrapper.findAll(".app-pagination button")[1].trigger("click");
    await flushPromises();
    await router.push("/?assistant=chats");
    await flushPromises();
    await router.push("/?assistant=artifacts");
    await flushPromises();
    expect(wrapper.get(".app-pagination").text()).toContain("Page 1");
    expect(list).toHaveBeenLastCalledWith({ limit: 20, cursor: undefined });
    wrapper.unmount();
  });

  it("opens a postmortem from a message and returns to the source chat without reply state", async () => {
    const chat = savedChat();
    chat.messages.push({
      role: "assistant", content: "Postmortem created", sequence: 1,
      artifacts: [{ id: "postmortem-1", type: "postmortem", label: "API outage", summary: "Requests failed" }],
    });
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    vi.spyOn(assistantApi, "getAssistantPostmortem").mockResolvedValue(savedPostmortem());
    const { wrapper, router } = await mountDrawer(`/?assistant=${chat.id}&reply=1&tab=events#active`);

    await wrapper.get('[aria-label="Open API outage"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ assistant: chat.id, tab: "events", artifact: "postmortem-1" });
    expect(wrapper.find(".assistant-chat-form").exists()).toBe(false);

    await wrapper.get('[aria-label="Back from artifact"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ assistant: chat.id, tab: "events" });
    expect(wrapper.text()).toContain("Postmortem created");
    expect(router.currentRoute.value.hash).toBe("#active");
    wrapper.unmount();
  });
});

describe("Assistant unread replies", () => {
  it("acknowledges the latest reply only when visible in the foreground and refreshes the list", async () => {
    const observers = mockReplyObserver();
    const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    const chat = { ...savedChat(), unread: true };
    chat.messages.push({ role: "assistant", content: "Saved reply", sequence: 1 });
    chat.messages.push({ role: "user", content: "Follow-up question", sequence: 2 });
    const getChat = vi.spyOn(assistantApi, "getAssistantChat").mockImplementation(async () => chat);
    const listChats = vi.spyOn(assistantApi, "listAssistantChats").mockImplementation(async () => ({ chats: [{ ...chat }] }));
    let finishRead!: () => void;
    const markRead = vi.spyOn(assistantApi, "markAssistantChatRead").mockImplementation(() =>
      new Promise<void>((resolve) => { finishRead = resolve; }));
    const { wrapper, router } = await mountDrawer("/?assistant=chats");
    expect(wrapper.find(".assistant-history-unread-dot").exists()).toBe(true);
    expect(wrapper.find(".assistant-history-actions-trigger").exists()).toBe(true);

    await wrapper.get(".assistant-history-open").trigger("click");
    await flushPromises();
    const background = observers.at(-1)!;
    expect(background.root).toBe(wrapper.get(".assistant-drawer-body").element);
    expect(background.target.getAttribute("data-reply-sequence")).toBe("1");
    background.emit(1);
    expect(markRead).not.toHaveBeenCalled();

    visibility.mockReturnValue("visible");
    document.dispatchEvent(new Event("visibilitychange"));
    await flushPromises();
    const foreground = observers.at(-1)!;
    expect(foreground).not.toBe(background);
    foreground.emit(0);
    expect(markRead).not.toHaveBeenCalled();
    foreground.emit(0.01);
    foreground.emit(0.5);
    expect(markRead).toHaveBeenCalledExactlyOnceWith(chat.id, 1);

    // A list GET that took its snapshot before the read update must not restore the dot.
    let resolveStaleList!: (result: { chats: AssistantChatHistory[] }) => void;
    listChats.mockImplementationOnce(() => new Promise((resolve) => { resolveStaleList = resolve; }));
    await router.push("/?assistant=chats");
    await flushPromises();
    chat.unread = false;
    finishRead();
    await flushPromises();
    expect(wrapper.find(".assistant-history-unread-dot").exists()).toBe(false);
    resolveStaleList({ chats: [{ ...chat, unread: true }] });
    await flushPromises();
    expect(wrapper.find(".assistant-history-unread-dot").exists()).toBe(false);

    await wrapper.get(".assistant-history-open").trigger("click");
    await flushPromises();
    observers.at(-1)!.emit(1);
    expect(markRead).toHaveBeenCalledTimes(1);
    expect(getChat).toHaveBeenCalledOnce();

    // A newer reply can be generated elsewhere while the drawer is on the list.
    chat.unread = true;
    chat.messages.push({ role: "assistant", content: "Newer saved reply", sequence: 3 });
    await router.push("/?assistant=chats");
    await flushPromises();
    expect(wrapper.find(".assistant-history-unread-dot").exists()).toBe(true);
    await wrapper.get(".assistant-history-open").trigger("click");
    await flushPromises();
    expect(getChat).toHaveBeenCalledTimes(2);
    expect(observers.at(-1)!.target.getAttribute("data-reply-sequence")).toBe("3");
    wrapper.unmount();
  });

  it.each([
    { position: "bottom", scrollTop: 400, newScrollTop: 700, button: false },
    { position: "older messages", scrollTop: 120, newScrollTop: 120, button: true },
  ])("handles a new reply while reading $position", async ({ scrollTop, newScrollTop, button }) => {
    const observers = mockReplyObserver();
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
    const chat = savedChat();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    const markRead = vi.spyOn(assistantApi, "markAssistantChatRead").mockResolvedValue(undefined);
    const { wrapper, store } = await mountDrawer(`/?assistant=${chat.id}`);
    const body = wrapper.get<HTMLElement>(".assistant-drawer-body").element;
    let top = scrollTop;
    Object.defineProperties(body, {
      clientHeight: { value: 200 },
      scrollHeight: { get: () => body.querySelector("[data-reply-sequence]") ? 900 : 600 },
      scrollTop: {
        get: () => top,
        set: (value: number) => { top = Math.min(value, body.scrollHeight - body.clientHeight); },
      },
    });

    await store.finishAssistantMessage({
      status: "completed", conversation_id: chat.id, request_id: "request", read_only: false,
      answer: "New answer", answer_sequence: 1,
    });
    await flushPromises();
    expect(body.scrollTop).toBe(newScrollTop);
    expect(wrapper.find(".assistant-new-reply").exists()).toBe(button);
    const reply = observers.at(-1)!;
    expect(reply.target.textContent).toContain("New answer");

    if (button) {
      reply.emit(0);
      expect(markRead).not.toHaveBeenCalled();
      expect(wrapper.get(".assistant-new-reply").text()).toBe("New reply");
      vi.spyOn(reply.target, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 580, 100, 200));
      await wrapper.get(".assistant-new-reply").trigger("click");
      expect(body.scrollTop).toBe(700);
      expect(markRead).not.toHaveBeenCalled();
    }

    reply.emit(0.1);
    await flushPromises();
    expect(wrapper.find(".assistant-new-reply").exists()).toBe(false);
    expect(markRead).toHaveBeenCalledExactlyOnceWith(chat.id, 1);
    wrapper.unmount();
  });

  it("clears the button on manual scroll or chat switch and ignores an observer from the previous chat", async () => {
    const observers = mockReplyObserver();
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
    const chat = savedChat();
    const other = { ...savedChat(), id: "other", unread: true };
    other.messages.push({ role: "assistant", content: "Other chat reply", sequence: 1 });
    const getChat = vi.spyOn(assistantApi, "getAssistantChat");
    getChat.mockResolvedValueOnce(chat).mockResolvedValueOnce(other);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    let finishRead!: () => void;
    const markRead = vi.spyOn(assistantApi, "markAssistantChatRead").mockImplementationOnce(() =>
      new Promise<void>((resolve) => { finishRead = resolve; })).mockResolvedValue(undefined);
    const { wrapper, router, store } = await mountDrawer(`/?assistant=${chat.id}`);
    const body = wrapper.get<HTMLElement>(".assistant-drawer-body").element;
    Object.defineProperties(body, {
      clientHeight: { value: 200 },
      scrollHeight: { value: 800 },
    });
    body.scrollTop = 80;

    for (const sequence of [1, 2]) {
      await store.finishAssistantMessage({
        status: "completed", conversation_id: chat.id, request_id: String(sequence), read_only: false,
        answer: "Reply", answer_sequence: sequence,
      });
      await flushPromises();
      expect(wrapper.find(".assistant-new-reply").exists()).toBe(true);
      if (sequence === 1) {
        observers.at(-1)!.emit(0.1);
        await flushPromises();
        expect(wrapper.find(".assistant-new-reply").exists()).toBe(false);
      }
    }

    const previous = observers.at(-1)!;
    await router.push("/?assistant=other");
    await flushPromises();
    expect(wrapper.find(".assistant-new-reply").exists()).toBe(false);
    previous.emit(1);
    finishRead();
    await flushPromises();
    expect(store.conversationID).toBe(other.id);
    expect(store.unreadReplySequence).toBe(1);
    expect(markRead).toHaveBeenCalledExactlyOnceWith(chat.id, 1);
    observers.at(-1)!.emit(1);
    expect(markRead).toHaveBeenLastCalledWith(other.id, 1);
    wrapper.unmount();
  });
});

describe("Assistant reply sharing", () => {
  const copyButton = 'button[aria-label="Copy reply text"]';
  const shareButton = 'button[aria-label="Share reply"]';
  const highlightedReply = ".assistant-chat-message-highlighted";
  const markdown = "**Saved reply**\n\n- Check the cluster";

  function chatWithReplies() {
    const chat = savedChat();
    chat.messages.push(
      { role: "assistant", content: markdown, sequence: 1, activity: [activityItem({ title: "Tool output" })],
        artifacts: [{ type: "git_branch", label: "branch-name" }] },
      { role: "user", content: "Next question", sequence: 2 },
      { role: "assistant", content: "Another answer", sequence: 3 },
    );
    return chat;
  }

  function mockScroll() {
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const body = this.closest(".assistant-drawer-body");
      const sequence = this.dataset.replySequence;
      if (sequence !== undefined && body) {
        return new DOMRect(0, Number(sequence) * 100 - body.scrollTop, 100, 40);
      }
      return new DOMRect(0, 0, 100, 200);
    });
    vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(200);
  }

  it("shares only the selected raw reply and resolves its URL under the router base while a new reply is pending", async () => {
    const share = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { share });
    const chat = { ...chatWithReplies(), title: "A saved title" };
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    const { wrapper, store } = await mountDrawer(`/?assistant=${chat.id}&tab=events#active`, "/swarm/production");
    store.pushMessage("system", "System message");
    store.pushMessage("user", "A new question");
    store.pending = true;
    await wrapper.vm.$nextTick();

    expect(wrapper.find(".assistant-activity-live").exists()).toBe(true);
    expect(wrapper.findAll(copyButton)).toHaveLength(2);
    expect(wrapper.findAll(shareButton)).toHaveLength(2);
    const actions = wrapper.get(".assistant-reply-actions");
    const copy = actions.get(copyButton).element;
    const shareAction = actions.get(shareButton);
    expect(copy.nextElementSibling).toBe(shareAction.element);
    expect(actions.element.nextElementSibling).toBe(wrapper.get(".assistant-activity-details").element);

    const click = shareAction.trigger("click");
    expect(share).toHaveBeenCalledExactlyOnceWith({
      title: chat.title,
      text: markdown,
      url: `${window.location.origin}/swarm/production/overview?assistant=${chat.id}&reply=1`,
    });
    await click;
    wrapper.unmount();
  });

  it("copies only the reply Markdown when the browser has no Web Share API", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    vi.stubGlobal("isSecureContext", true);
    const chat = chatWithReplies();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    const { wrapper } = await mountDrawer(`/?assistant=${chat.id}`);

    expect(wrapper.findAll(".assistant-chat-message-assistant")).toHaveLength(2);
    expect(wrapper.find(shareButton).exists()).toBe(false);
    await wrapper.get(copyButton).trigger("click");
    await flushPromises();
    expect(writeText).toHaveBeenCalledExactlyOnceWith(markdown);
    expect(wrapper.get(".assistant-reply-actions").get("button").attributes("aria-label")).toBe("Copied");
    wrapper.unmount();
  });

  it("shows a localized error on the selected reply and leaves no error after cancellation", async () => {
    const share = vi.fn()
      .mockRejectedValueOnce(new DOMException("Blocked", "NotAllowedError"))
      .mockRejectedValueOnce(new DOMException("Dismissed", "AbortError"));
    vi.stubGlobal("navigator", { share });
    const chat = chatWithReplies();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    const { wrapper } = await mountDrawer(`/?assistant=${chat.id}`);
    const replies = wrapper.findAll(".assistant-chat-message-assistant");

    await replies[0]!.get(shareButton).trigger("click");
    await flushPromises();
    expect(replies[0]!.get('[role="alert"]').text()).toBe("Could not share this reply. Try again.");
    expect(replies[1]!.find('[role="alert"]').exists()).toBe(false);

    await replies[0]!.get(shareButton).trigger("click");
    await flushPromises();
    expect(wrapper.find(".assistant-share-error").exists()).toBe(false);
    wrapper.unmount();
  });

  it("waits for chat history, scrolls to the linked reply and moves between replies without reloading", async () => {
    mockScroll();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const chat = chatWithReplies();
    let finishLoad!: (chat: AssistantChatHistory) => void;
    const getChat = vi.spyOn(assistantApi, "getAssistantChat").mockImplementation(() =>
      new Promise((resolve) => { finishLoad = resolve; }));
    const { wrapper, router } = await mountDrawer(`/overview?assistant=${chat.id}&reply=1`);
    const body = wrapper.get<HTMLElement>(".assistant-drawer-body").element;

    expect(useUIStore().assistantDrawerOpen).toBe(true);
    expect(wrapper.find(highlightedReply).exists()).toBe(false);
    finishLoad(chat);
    await flushPromises();
    expect(body.scrollTop).toBe(100);
    expect(wrapper.get(highlightedReply).get("[data-reply-sequence]").attributes("data-reply-sequence")).toBe("1");

    await router.push({ query: { assistant: chat.id, reply: "3" } });
    await flushPromises();
    expect(body.scrollTop).toBe(300);
    expect(wrapper.get(highlightedReply).get("[data-reply-sequence]").attributes("data-reply-sequence")).toBe("3");
    expect(getChat).toHaveBeenCalledOnce();

    await vi.advanceTimersByTimeAsync(2000);
    expect(wrapper.find(highlightedReply).exists()).toBe(false);
    expect(body.scrollTop).toBe(300);
    wrapper.unmount();
  });

  it.each(["", "&reply=abc", "&reply", "&reply=1.5", "&reply=-1", "&reply=9007199254740992",
    "&reply=1&reply=3", "&reply=2", "&reply=99"])("opens the chat normally for query suffix %j", async (suffix) => {
    mockScroll();
    const chat = chatWithReplies();
    vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(chat);
    const { wrapper } = await mountDrawer(`/overview?assistant=${chat.id}${suffix}`);

    expect(useUIStore().assistantDrawerOpen).toBe(true);
    expect(wrapper.text()).toContain("Another answer");
    expect(wrapper.find(highlightedReply).exists()).toBe(false);
    expect(wrapper.get<HTMLElement>(".assistant-drawer-body").element.scrollTop).toBe(800);
    wrapper.unmount();
  });

  it.each([
    { button: "Back to chats", assistant: "chats" },
    { button: "New chat", assistant: "new" },
    { button: "Close assistant", assistant: undefined },
  ])("clears reply on $button and keeps other route state", async ({ button, assistant }) => {
    const chat = chatWithReplies();
    const other = { ...savedChat(), id: "other", title: "Other chat" };
    vi.spyOn(assistantApi, "getAssistantChat").mockImplementation(async (id) => id === chat.id ? chat : other);
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [other] });
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions: [] });
    const { wrapper, router } = await mountDrawer(`/overview?assistant=${chat.id}&reply=1&stack=demo#active`);

    await wrapper.get(`[aria-label="${button}"]`).trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual(assistant ? { assistant, stack: "demo" } : { stack: "demo" });
    expect(router.currentRoute.value.hash).toBe("#active");
    expect(wrapper.find(highlightedReply).exists()).toBe(false);

    if (assistant === "chats") {
      await wrapper.get('button[title="Other chat"]').trigger("click");
      await flushPromises();
      expect(router.currentRoute.value.query).toEqual({ assistant: other.id, stack: "demo" });
    }
    wrapper.unmount();
  });
});

describe("Assistant chat actions", () => {
  function useDesktopActions(): void {
    vi.spyOn(window, "matchMedia").mockImplementation((query) => ({
      matches: false,
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    } as unknown as MediaQueryList));
  }

  function currentPopover(): HTMLElement {
    return [...document.querySelectorAll<HTMLElement>(".assistant-chat-actions-popover")].at(-1)!;
  }

  function chats() {
    const first = {
      ...savedChat(),
      token_usage: { total_tokens: 21600, input_tokens: 18200, output_tokens: 3400 },
    };
    const second = {
      ...savedChat(),
      id: "chat-2",
      title: "Outbox status",
      updated_at: "2026-11-20T10:00:00Z",
      token_usage: undefined,
    };
    return { first, second };
  }

  it("replaces per-chat usage icons with one anchored actions dialog using loaded usage", async () => {
    const { first, second } = chats();
    const list = vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first, second] });
    const { wrapper } = await mountDrawer("/?assistant=chats");

    expect(wrapper.find('[aria-label="Assistant usage"]').exists()).toBe(true);
    expect(wrapper.find(".assistant-history-stats").exists()).toBe(false);
    const triggers = wrapper.findAll(".assistant-history-actions-trigger");
    expect(triggers).toHaveLength(2);
    expect(triggers[0]!.attributes("aria-haspopup")).toBe("dialog");
    expect(triggers[0]!.attributes("aria-expanded")).toBe("false");

    await triggers[0]!.trigger("click");
    await flushPromises();
    const popover = currentPopover();
    expect(popover).not.toBeNull();
    expect(popover.getAttribute("role")).toBe("dialog");
    expect(popover.textContent).toContain(first.title);
    expect([...popover.querySelectorAll("dt")].map((node) => node.textContent)).toEqual([
      "Total tokens", "Input", "Output",
    ]);
    expect([...popover.querySelectorAll("dd")].map((node) => node.textContent)).toEqual([
      "21,600", "18,200", "3,400",
    ]);
    expect(popover.textContent).not.toContain("Token usage");
    expect(popover.textContent).not.toContain("Delete");
    expect(popover.querySelector(".assistant-chat-actions-postmortem")).toBeNull();
    expect(document.querySelector(".app-drawer-backdrop")).toBeNull();
    expect(list).toHaveBeenCalledOnce();

    await triggers[1]!.trigger("click");
    await flushPromises();
    expect(document.querySelectorAll(".assistant-chat-actions-popover")).toHaveLength(1);
    const secondPopover = document.querySelector<HTMLElement>(".assistant-chat-actions-popover")!;
    expect(secondPopover.textContent).toContain(second.title);
    expect([...secondPopover.querySelectorAll("dd")].map((node) => node.textContent)).toEqual(["—", "—", "—"]);
    wrapper.unmount();
  });

  it("generates a postmortem only for an incident chat, refreshes the chat, and opens the viewer", async () => {
    const { first } = chats();
    first.incident_investigation = true;
    first.messages.push({
      role: "assistant", content: "Postmortem created", sequence: 1,
      artifacts: [{ id: "postmortem-1", type: "postmortem", label: "API outage" }],
    });
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const getChat = vi.spyOn(assistantApi, "getAssistantChat").mockResolvedValue(first);
    let finish!: (value: AssistantPostmortem) => void;
    const generate = vi.spyOn(assistantApi, "generateAssistantPostmortem")
      .mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
    vi.spyOn(assistantApi, "getAssistantPostmortem").mockResolvedValue(savedPostmortem());
    const { wrapper, router } = await mountDrawer("/?assistant=chats&tab=alerts#active");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const action = document.querySelector<HTMLButtonElement>(".assistant-chat-actions-postmortem")!;
    expect(action).not.toBeNull();
    expect(action.textContent?.trim()).toBe("Generate postmortem");
    action.click();
    await flushPromises();
    expect(action.disabled).toBe(true);
    expect(action.textContent).toContain("Generating postmortem");
    expect(generate).toHaveBeenCalledExactlyOnceWith(first.id);

    finish(savedPostmortem());
    await flushPromises();
    expect(getChat).toHaveBeenCalledExactlyOnceWith(first.id, undefined);
    expect(router.currentRoute.value.query).toEqual({ assistant: first.id, tab: "alerts", artifact: "postmortem-1" });
    expect(wrapper.get(".assistant-postmortem article h2").text()).toBe("API outage");
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();
    wrapper.unmount();
  });

  it("keeps chat actions open and shows a postmortem generation error", async () => {
    const { first } = chats();
    first.incident_investigation = true;
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    vi.spyOn(assistantApi, "generateAssistantPostmortem").mockRejectedValue(new Error("Chat is busy"));
    const { wrapper } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    document.querySelector<HTMLButtonElement>(".assistant-chat-actions-postmortem")!.click();
    await flushPromises();

    const popover = currentPopover();
    expect(popover).not.toBeNull();
    expect(popover.querySelector('[role="alert"]')?.textContent).toContain("Chat is busy");
    expect(popover.querySelector<HTMLButtonElement>(".assistant-chat-actions-postmortem")?.disabled).toBe(false);
    wrapper.unmount();
  });

  it.each([
    ["en", "Download Markdown"],
    ["ru", "Скачать Markdown"],
  ] as const)("links to the selected chat export without Web Share (%s)", async (locale, label) => {
    useDesktopActions();
    i18n.global.locale.value = locale;
    const { first } = chats();
    first.id = "chat+42";
    first.read_only = true;
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const load = vi.spyOn(assistantApi, "getAssistantChat");
    const { wrapper } = await mountDrawer("/?assistant=chats");
    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();

    const link = currentPopover().querySelector<HTMLAnchorElement>("a[download]")!;
    expect(link.textContent?.trim()).toBe(label);
    expect(link.getAttribute("href")).toBe("/api/v1/assistant/chats/chat%2B42/export.md");
    expect(load).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("shares the selected chat URL through the existing Web Share flow", async () => {
    const share = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { share });
    const { first } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const { wrapper } = await mountDrawer("/?assistant=chats&stack=demo", "/swarm/production");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const shareAction = document.querySelector<HTMLButtonElement>(".assistant-chat-actions-share")!;
    const editAction = document.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!;
    expect(shareAction.textContent?.trim()).toBe("Share");

    editAction.focus();
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", shiftKey: true, bubbles: true, cancelable: true }));
    expect(document.activeElement).toBe(currentPopover().querySelector("a[download]"));
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true }));
    expect(document.activeElement).toBe(editAction);

    shareAction.click();
    expect(share).toHaveBeenCalledExactlyOnceWith({
      title: first.title,
      url: `${window.location.origin}/swarm/production/overview?assistant=${first.id}`,
    });
    await flushPromises();
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();
    wrapper.unmount();
  });

  it("keeps chat actions open and shows a localized Web Share error", async () => {
    const share = vi.fn().mockRejectedValue(new DOMException("Blocked", "NotAllowedError"));
    vi.stubGlobal("navigator", { share });
    const { first } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const { wrapper } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    document.querySelector<HTMLButtonElement>(".assistant-chat-actions-share")!.click();
    await flushPromises();

    const popover = currentPopover();
    expect(popover).not.toBeNull();
    expect(popover.querySelector('[role="alert"]')?.textContent).toBe("Could not share this chat. Try again.");
    wrapper.unmount();
  });

  it("closes the desktop popover on outside click, Escape, scroll and resize and restores focus", async () => {
    const { first } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const { wrapper } = await mountDrawer("/?assistant=chats");
    const trigger = wrapper.get<HTMLButtonElement>(".assistant-history-actions-trigger");

    const open = async () => {
      await trigger.trigger("click");
      await flushPromises();
      expect(document.querySelector(".assistant-chat-actions-popover")).not.toBeNull();
    };

    await open();
    document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    await flushPromises();
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();
    expect(document.activeElement).toBe(trigger.element);

    await open();
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    await flushPromises();
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();

    await open();
    window.dispatchEvent(new Event("scroll"));
    await flushPromises();
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();

    await open();
    window.dispatchEvent(new Event("resize"));
    await flushPromises();
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();
    wrapper.unmount();
  });

  it("opens actions for the held chat without navigating or restoring focus to a row", async () => {
    vi.useFakeTimers();
    vi.spyOn(window, "matchMedia").mockImplementation(query => ({
      matches: query.includes("pointer: coarse"),
      addEventListener: vi.fn(), removeEventListener: vi.fn(),
    } as unknown as MediaQueryList));
    const { first, second } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first, second] });
    const { wrapper, router } = await mountDrawer("/?assistant=chats");
    try {
      const row = wrapper.get<HTMLButtonElement>(`button[title="${second.title}"]`);
      row.element.focus();
      await row.trigger("touchstart", { touches: [{ clientX: 20, clientY: 30 }] });
      await vi.advanceTimersByTimeAsync(500);
      const release = new Event("touchend", { cancelable: true, bubbles: true });
      if (row.element.dispatchEvent(release)) row.element.click();
      await flushPromises();

      const sheet = document.querySelector('[role="dialog"]')!;
      expect(document.activeElement).toBe(sheet.querySelector("h2"));
      expect(sheet.querySelector("a[download]")?.getAttribute("href")).toBe(`/api/v1/assistant/chats/${second.id}/export.md`);
      expect(router.currentRoute.value.query.assistant).toBe("chats");
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      await flushPromises();
      expect(document.querySelector('[role="dialog"]')).toBeNull();
      expect(document.activeElement).not.toBe(row.element);
    } finally {
      wrapper.unmount();
    }
  });

  it("uses a viewport-edge mobile bottom sheet and closes it through AppDrawer", async () => {
    const listeners = new Set<(event: MediaQueryListEvent) => void>();
    const mobileQuery = {
      matches: true,
      media: "(max-width: 640px)",
      addEventListener: (_: string, listener: (event: MediaQueryListEvent) => void) => { listeners.add(listener); },
      removeEventListener: (_: string, listener: (event: MediaQueryListEvent) => void) => { listeners.delete(listener); },
    } as unknown as MediaQueryList;
    vi.spyOn(window, "matchMedia").mockImplementation((query) => query === mobileQuery.media
      ? mobileQuery
      : { ...mobileQuery, matches: false, media: query } as MediaQueryList);
    const { first } = chats();
    first.incident_investigation = true;
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const { wrapper, router } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const layer = document.querySelector<HTMLElement>(".app-drawer-layer")!;
    expect(layer).not.toBeNull();
    expect(layer.classList).toContain("app-drawer-layer--mobile-viewport-edge");
    expect(layer.parentElement).toBe(document.body);
    expect(layer.querySelector(".app-drawer-backdrop")).not.toBeNull();
    expect(layer.querySelector(".assistant-chat-actions-sheet")).not.toBeNull();
    expect(layer.querySelector(".assistant-chat-actions-postmortem")?.textContent).toContain("Generate postmortem");
    expect(layer.querySelector("a[download]")?.getAttribute("href")).toBe(`/api/v1/assistant/chats/${first.id}/export.md`);
    expect(layer.querySelector(".app-drawer-close")).toBeNull();
    expect(layer.querySelector('[aria-label="Edit chat title"]')).not.toBeNull();
    expect(wrapper.find(".assistant-history-form .assistant-composer").exists()).toBe(true);
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();

    (layer.querySelector(".app-drawer-backdrop") as HTMLElement).click();
    await flushPromises();
    expect(document.querySelector(".app-drawer-layer")).toBeNull();

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const reopenedLayer = document.querySelector<HTMLElement>(".app-drawer-layer")!;
    reopenedLayer.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!.click();
    await flushPromises();
    expect(reopenedLayer.querySelector<HTMLInputElement>(".assistant-chat-title-input")?.value).toBe(first.title);

    router.back();
    await flushPromises();
    expect(document.querySelector(".app-drawer-layer")).not.toBeNull();
    expect(reopenedLayer.querySelector(".assistant-chat-title-input")).toBeNull();

    await router.push("/");
    await flushPromises();
    expect(document.querySelector(".app-drawer-layer")).toBeNull();
    wrapper.unmount();
  });

  it("closes actions when the responsive presentation changes instead of keeping a hidden dialog", async () => {
    let mobile = false;
    let listener: ((event: MediaQueryListEvent) => void) | undefined;
    const query = {
      get matches() { return mobile; },
      media: "(max-width: 640px)",
      addEventListener: (_: string, callback: (event: MediaQueryListEvent) => void) => { listener = callback; },
      removeEventListener: vi.fn(),
    } as unknown as MediaQueryList;
    vi.spyOn(window, "matchMedia").mockImplementation((value) => value === query.media
      ? query
      : { ...query, matches: false, media: value } as MediaQueryList);
    const { first } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const { wrapper } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(1);
    mobile = true;
    listener?.({ matches: true } as MediaQueryListEvent);
    await flushPromises();
    expect(document.querySelectorAll('[role="dialog"]')).toHaveLength(0);
    wrapper.unmount();
  });

  it("edits the title inline, selects the current title, and saves through the check button", async () => {
    useDesktopActions();
    const { first, second } = chats();
    const originalUpdatedAt = first.updated_at;
    const list = vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first, second] });
    const rename = vi.spyOn(assistantApi, "renameAssistantChat").mockResolvedValue({ title: "Server title" });
    const { wrapper, store } = await mountDrawer("/?assistant=chats");
    store.conversationID = first.id;
    store.conversationTitle = first.title;

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const popover = currentPopover();
    expect(popover.querySelector(".assistant-chat-actions-rename")).toBeNull();
    expect(document.querySelector(".assistant-chat-rename-card")).toBeNull();
    popover.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!.click();
    await flushPromises();

    const input = popover.querySelector<HTMLInputElement>(".assistant-chat-title-input")!;
    const save = () => popover.querySelector<HTMLButtonElement>('[aria-label="Save chat title"]')!;
    expect(document.activeElement).toBe(input);
    expect(input.value).toBe(first.title);
    expect(input.selectionStart).toBe(0);
    expect(input.selectionEnd).toBe(first.title.length);
    expect(save().disabled).toBe(false);

    input.value = "   ";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await flushPromises();
    expect(save().disabled).toBe(true);

    input.value = "😀".repeat(61);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await flushPromises();
    expect(save().disabled).toBe(true);
    expect(popover.querySelector('[role="alert"]')?.textContent).toContain("60");

    input.value = "😀".repeat(40);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await flushPromises();
    expect(save().disabled).toBe(false);

    input.value = "  Renamed 😀  ";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    save().click();
    await flushPromises();

    expect(rename).toHaveBeenCalledExactlyOnceWith(first.id, "Renamed 😀");
    expect(store.chats.map((chat) => chat.id)).toEqual([first.id, second.id]);
    expect(store.chats[0]!.title).toBe("Server title");
    expect(store.chats[0]!.updated_at).toBe(originalUpdatedAt);
    expect(store.conversationTitle).toBe("Server title");
    expect(list).toHaveBeenCalledOnce();
    expect(popover.querySelector(".assistant-chat-title-input")).toBeNull();
    expect(popover.querySelector("h2")?.textContent).toBe("Server title");
    wrapper.unmount();
  });

  it("keeps the desktop actions open when a long title input scrolls during selection", async () => {
    useDesktopActions();
    const { first } = chats();
    first.title = "Investigate repeated production API failures across the cluster";
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const { wrapper } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const popover = currentPopover();
    popover.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!.click();
    await flushPromises();
    const input = popover.querySelector<HTMLInputElement>(".assistant-chat-title-input")!;

    input.dispatchEvent(new Event("scroll"));
    await flushPromises();

    expect(document.body.contains(popover)).toBe(true);
    expect(input.value).toBe(first.title);
    expect(document.activeElement).toBe(input);
    wrapper.unmount();
  });

  it("saves through Enter and prevents Enter from submitting another form", async () => {
    useDesktopActions();
    const { first } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const rename = vi.spyOn(assistantApi, "renameAssistantChat").mockResolvedValue({ title: "Saved with Enter" });
    const { wrapper } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const popover = currentPopover();
    popover.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!.click();
    await flushPromises();
    const input = popover.querySelector<HTMLInputElement>(".assistant-chat-title-input")!;
    input.value = "  Saved with Enter  ";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    await flushPromises();

    expect(rename).toHaveBeenCalledExactlyOnceWith(first.id, "Saved with Enter");
    expect(popover.querySelector(".assistant-chat-title-input")).toBeNull();
    wrapper.unmount();
  });

  it("cancels inline editing on Escape before closing the actions window", async () => {
    useDesktopActions();
    const { first } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const rename = vi.spyOn(assistantApi, "renameAssistantChat");
    const { wrapper } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const popover = currentPopover();
    popover.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!.click();
    await flushPromises();
    const input = popover.querySelector<HTMLInputElement>(".assistant-chat-title-input")!;
    input.value = "Discard me";
    input.dispatchEvent(new Event("input", { bubbles: true }));

    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    await flushPromises();
    expect(popover.querySelector(".assistant-chat-title-input")).toBeNull();
    expect(document.querySelector(".assistant-chat-actions-popover")).not.toBeNull();
    expect(popover.querySelector("h2")?.textContent).toBe(first.title);
    expect(rename).not.toHaveBeenCalled();

    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    await flushPromises();
    expect(document.querySelector(".assistant-chat-actions-popover")).toBeNull();
    wrapper.unmount();
  });

  it("rejects an empty title and exits without a request when the trimmed title is unchanged", async () => {
    useDesktopActions();
    const { first } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first] });
    const rename = vi.spyOn(assistantApi, "renameAssistantChat");
    const { wrapper } = await mountDrawer("/?assistant=chats");

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const popover = currentPopover();
    popover.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!.click();
    await flushPromises();
    const input = popover.querySelector<HTMLInputElement>(".assistant-chat-title-input")!;
    const save = () => popover.querySelector<HTMLButtonElement>('[aria-label="Save chat title"]')!;
    input.value = "   ";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await flushPromises();
    expect(save().disabled).toBe(true);
    save().click();
    expect(popover.querySelector(".assistant-chat-title-input")).not.toBeNull();

    input.value = `  ${first.title}  `;
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await flushPromises();
    save().click();
    await flushPromises();
    expect(rename).not.toHaveBeenCalled();
    expect(popover.querySelector(".assistant-chat-title-input")).toBeNull();
    wrapper.unmount();
  });

  it("keeps inline editing open after an API error and blocks duplicate saves", async () => {
    useDesktopActions();
    const { first, second } = chats();
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [first, second] });
    let rejectRename!: (reason: Error) => void;
    const rename = vi.spyOn(assistantApi, "renameAssistantChat")
      .mockImplementationOnce(() => new Promise((_, reject) => { rejectRename = reject; }))
      .mockResolvedValueOnce({ title: "Retry title" });
    const { wrapper, store } = await mountDrawer("/?assistant=chats");
    store.conversationID = second.id;
    store.conversationTitle = second.title;

    await wrapper.get(".assistant-history-actions-trigger").trigger("click");
    await flushPromises();
    const popover = currentPopover();
    popover.querySelector<HTMLButtonElement>('[aria-label="Edit chat title"]')!.click();
    await flushPromises();
    const input = popover.querySelector<HTMLInputElement>(".assistant-chat-title-input")!;
    const save = () => popover.querySelector<HTMLButtonElement>('[aria-label="Save chat title"]')!;
    input.value = "Retry title";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    save().click();
    save().click();
    await flushPromises();
    expect(rename).toHaveBeenCalledOnce();
    expect(save().disabled).toBe(true);

    rejectRename(new Error("Rename conflict"));
    await flushPromises();
    expect(popover.querySelector('[role="alert"]')?.textContent).toContain("Rename conflict");
    expect(input.value).toBe("Retry title");
    expect(popover.querySelector(".assistant-chat-title-input")).not.toBeNull();

    save().click();
    await flushPromises();
    expect(rename).toHaveBeenCalledTimes(2);
    expect(store.chats[0]!.title).toBe("Retry title");
    expect(store.conversationTitle).toBe(second.title);
    wrapper.unmount();
  });
});

async function mountDrawer(path: string, base?: string) {
  const pinia = createPinia();
  const router = createRouter({ history: createMemoryHistory(base), routes });
  await router.push(path);
  const wrapper = mount(AssistantDrawer, { attachTo: document.body, global: { plugins: [pinia, router] } });
  await flushPromises();
  return { wrapper, router, store: useAssistantStore(pinia) };
}

function mockReplyObserver() {
  const observers: Array<{ root: IntersectionObserverInit["root"]; target: Element; emit: (ratio: number) => void }> = [];
  vi.stubGlobal("IntersectionObserver", class {
    constructor(
      readonly callback: IntersectionObserverCallback,
      readonly options: IntersectionObserverInit,
    ) {}

    observe(target: Element) {
      observers.push({
        root: this.options.root,
        target,
        emit: (ratio) => this.callback([{
          target, isIntersecting: ratio > 0, intersectionRatio: ratio,
        } as IntersectionObserverEntry], this as unknown as IntersectionObserver),
      });
    }

    disconnect() {}
  });
  return observers;
}

describe("Assistant message attachments", () => {
  const pageA = "/services/prod/api";
  const pageB = "/services/prod/worker";
  const serviceA = { type: "service", params: { stack: "prod", service: "api" } } as const;

  async function mountAttachedDrawer(assistant = "new", suggestions: AssistantSuggestion[] = []) {
    const router = createRouter({ history: createMemoryHistory(), routes });
    const pinia = createPinia();
    vi.spyOn(assistantApi, "getAssistantSuggestions").mockResolvedValue({ suggestions });
    vi.spyOn(assistantApi, "listAssistantChats").mockResolvedValue({ chats: [] });
    vi.spyOn(assistantApi, "getAssistantChat").mockImplementation(async (id) => ({
      id, title: "Test chat", created_at: "", updated_at: "", read_only: false, unread: false,
      incident_investigation: false, messages: [],
    }));
    await router.push(`${pageA}?assistant=${assistant}`);
    const wrapper = mount(AssistantDrawer, { global: { plugins: [pinia, router] } });
    await flushPromises();
    return { wrapper, router };
  }

  it("keeps the original service attached to a prepared draft across navigation and editing", async () => {
    const { wrapper, router } = await mountAttachedDrawer();
    const chip = ".assistant-chat-form .assistant-context-chip";
    expect(wrapper.get(chip).text()).toBe("prod / api");
    await openNewAssistantChat(router, "prepared");
    const assistant = useAssistantStore();
    expect(assistant.chatMode).toBe("prepared");
    assistant.prefilledPrompt = { text: "Check usage", context: [serviceA] };
    await flushPromises();
    const input = wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea");
    expect(input.element.value).toBe("Check usage");
    expect(wrapper.get(chip).text()).toBe("prod / api");
    await router.push(`${pageB}?assistant=new`);
    expect(wrapper.get(chip).text()).toBe("prod / api");
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    await input.setValue("Check memory usage");
    await wrapper.get(".assistant-chat-form").trigger("submit");
    await flushPromises();
    expect(send.mock.calls[0][0].message).toBe("Check memory usage");
    expect(send.mock.calls[0][0].context).toEqual([serviceA]);
    expect(wrapper.get(".assistant-chat-message-user .assistant-context-chip").text()).toBe("prod / api");
    expect(input.element.value).toBe("");
    expect(wrapper.find(chip).exists()).toBe(false);
    await wrapper.get('button[aria-label="New chat"]').trigger("click");
    await flushPromises();
    expect(assistant.chatMode).toBe("empty");
    expect(wrapper.get(chip).text()).toBe("prod / worker");
    wrapper.unmount();
  });

  it("drops the prepared text and service when starting a blank chat before sending", async () => {
    const { wrapper, router } = await mountAttachedDrawer();
    await openNewAssistantChat(router, "prepared");
    useAssistantStore().prefilledPrompt = { text: "Check usage", context: [serviceA] };
    await router.push(`${pageB}?assistant=new`);
    await wrapper.get('button[aria-label="New chat"]').trigger("click");
    await flushPromises();
    expect(wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea").element.value).toBe("");
    expect(wrapper.get(".assistant-chat-form .assistant-context-chip").text()).toBe("prod / worker");
    wrapper.unmount();
  });

  it("restores a rejected prepared draft and lets the user remove its service without attaching the page", async () => {
    const { wrapper, router } = await mountAttachedDrawer();
    await openNewAssistantChat(router, "prepared");
    useAssistantStore().prefilledPrompt = { text: "Check usage", context: [serviceA] };
    const send = vi.spyOn(assistantApi, "sendAssistantChat")
      .mockRejectedValueOnce(new ApiError("Invalid service", 400, { error_code: "invalid_context" }))
      .mockResolvedValueOnce({ status: "completed", conversation_id: "chat-1", request_id: "request", answer: "OK" });
    await flushPromises();
    const form = wrapper.get(".assistant-chat-form");
    const input = form.get("textarea");
    await input.setValue("Check CPU over 7d");
    await form.trigger("submit");
    await flushPromises();
    expect(input.element.value).toBe("Check CPU over 7d");
    expect(form.get(".assistant-context-chip").text()).toBe("prod / api");
    await form.get(".assistant-context-remove").trigger("click");
    await router.push(`${pageB}?assistant=new`);
    expect(form.find(".assistant-context-chip").exists()).toBe(false);
    await form.trigger("submit");
    await flushPromises();
    expect(send.mock.calls[1][0].message).toBe("Check CPU over 7d");
    expect(send.mock.calls[1][0]).not.toHaveProperty("context");
    wrapper.unmount();
  });

  it("keeps dismissal through sends, reopens and query changes until the object changes", async () => {
    const { wrapper, router } = await mountAttachedDrawer();
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    const composer = ".assistant-chat-form";
    const chip = `${composer} .assistant-context-chip`;
    expect(wrapper.get(chip).text()).toBe("prod / api");
    const remove = wrapper.get(`${chip} button`);
    expect(remove.attributes("type")).toBe("button");
    expect(remove.attributes("aria-label")).toBe("Remove prod / api");
    await remove.trigger("click");
    expect(send).not.toHaveBeenCalled();
    for (const text of ["First", "Second"]) {
      await wrapper.get(`${composer} textarea`).setValue(text);
      await wrapper.get(composer).trigger("submit");
      await flushPromises();
      expect(send.mock.lastCall?.[0]).toMatchObject({ message: text });
      expect(send.mock.lastCall?.[0]).not.toHaveProperty("context");
      expect(wrapper.find(chip).exists()).toBe(false);
    }
    await router.push(pageA);
    await router.push(`${pageA}?assistant=chat-2&reply=2`);
    await flushPromises();
    expect(wrapper.find(chip).exists()).toBe(false);
    await router.push(`${pageA}?assistant=new`);
    expect(wrapper.find(chip).exists()).toBe(false);
    await router.push(`${pageB}?assistant=new`);
    expect(wrapper.get(chip).text()).toBe("prod / worker");
    await router.push(`${pageA}?assistant=new`);
    expect(wrapper.get(chip).text()).toBe("prod / api");
    wrapper.unmount();
  });

  it.each(["new", "chats"])("only attaches the page to the first question from %s", async (start) => {
    const { wrapper, router } = await mountAttachedDrawer(start);
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    const form = wrapper.get(start === "new" ? ".assistant-chat-form" : ".assistant-history-form");
    await form.get("textarea").setValue("Check the service");
    await form.trigger("submit");
    await flushPromises();
    expect(send.mock.calls[0][0].context).toEqual([serviceA]);
    const chip = ".assistant-chat-form .assistant-context-chip";
    expect(wrapper.find(chip).exists()).toBe(false);

    await router.push(pageA);
    await router.push(`${pageA}?assistant=chats`);
    await flushPromises();
    await router.push(`${pageA}?assistant=chat-1`);
    await flushPromises();
    expect(assistantApi.getAssistantChat).not.toHaveBeenCalled();
    expect(wrapper.get(".assistant-chat-message-user .assistant-context-chip").text()).toBe("prod / api");
    expect(wrapper.find(chip).exists()).toBe(false);
    await wrapper.get(".assistant-chat-form textarea").setValue("Continue");
    await wrapper.get(".assistant-chat-form").trigger("submit");
    await flushPromises();
    expect(send.mock.calls[1][0]).toMatchObject({ conversation_id: "chat-1", message: "Continue" });
    expect(send.mock.calls[1][0]).not.toHaveProperty("context");
    wrapper.unmount();
  });

  it("omits page context when opening a saved chat even if it has no messages", async () => {
    const { wrapper, router } = await mountAttachedDrawer("chat-2");
    const chip = ".assistant-chat-form .assistant-context-chip";
    expect(wrapper.find(chip).exists()).toBe(false);
    await router.push(`${pageB}?assistant=chat-2`);
    expect(wrapper.find(chip).exists()).toBe(false);
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-2", request_id: "request", answer: "Test reply",
    });
    await wrapper.get(".assistant-chat-form textarea").setValue("Continue");
    await wrapper.get(".assistant-chat-form").trigger("submit");
    await flushPromises();
    expect(send.mock.calls[0][0]).toMatchObject({ conversation_id: "chat-2", message: "Continue" });
    expect(send.mock.calls[0][0]).not.toHaveProperty("context");
    wrapper.unmount();
  });

  it("keeps the first question snapshot during navigation and leaves polling free of attachments", async () => {
    const { wrapper, router } = await mountAttachedDrawer();
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValueOnce({
      status: "in_progress", conversation_id: "chat-1", request_id: "request", poll_after_ms: 100,
    }).mockResolvedValueOnce({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    await wrapper.get(".assistant-chat-form textarea").setValue("Why is it restarting?");
    await wrapper.get(".assistant-chat-form").trigger("submit");
    await flushPromises();
    expect(send.mock.calls[0]?.[0].context).toEqual([serviceA]);

    await router.push(`${pageB}?assistant=chat-1`);
    await flushPromises();
    expect(wrapper.find(".assistant-chat-form .assistant-context-chip").exists()).toBe(false);
    const historical = wrapper.get(".assistant-chat-message-user .assistant-context-chip");
    expect(historical.text()).toBe("prod / api");
    expect(historical.find("button").exists()).toBe(false);
    await vi.advanceTimersByTimeAsync(100);
    expect(send.mock.calls[1]?.[0]).toEqual({
      conversation_id: "chat-1", request_id: "request", wait_timeout_ms: 750,
    });
    wrapper.unmount();
  });

  it("renders stored references and uses the original question for a Selection", async () => {
    const { wrapper, router } = await mountAttachedDrawer();
    vi.mocked(assistantApi.getAssistantChat).mockResolvedValue({
      id: "stored", title: "Test chat", created_at: "", updated_at: "", read_only: false, unread: false,
      incident_investigation: false,
      messages: [
        { role: "user", sequence: 0, content: "Check it", context: [serviceA, {
          type: "task", params: { task_id: "jep5mwqqy2q8kgx3j7csf1z6p" },
        }] },
        { role: "assistant", sequence: 1, content: "Which output?", selection: { options: [{ label: "Logs", value: "logs" }] } },
      ],
    });
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "stored", request_id: "request", answer: "Test reply",
    });
    await router.push(`${pageB}?assistant=stored`);
    await flushPromises();
    expect(wrapper.findAll(".assistant-chat-message-user .assistant-context-chip")).toHaveLength(2);
    expect(wrapper.find(".assistant-chat-form .assistant-context-chip").exists()).toBe(false);
    await wrapper.get(".assistant-selection button").trigger("click");
    expect(send.mock.lastCall?.[0]).toMatchObject({
      message: "logs", context: [serviceA, { type: "task", params: { task_id: "jep5mwqqy2q8kgx3j7csf1z6p" } }],
    });
    wrapper.unmount();
  });

  it.each([
    { id: "latest-service-logs", context: [{ type: "service", params: { stack: "jobs", service: "worker" } }] },
    { id: "latest-alert", context: [{ type: "alert", params: { alert_id: "550e8400-e29b-41d4-a716-446655440000" } }] },
    { id: "cluster-state" },
    { id: "today-deployments" },
  ] satisfies Partial<AssistantSuggestion>[])("sends only the target of $id from a different service page", async (item) => {
    const suggestion: AssistantSuggestion = { ...item, title: "Test suggestion", prompt: "Check it" };
    const { wrapper } = await mountAttachedDrawer("new", [suggestion]);
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    expect(wrapper.get(".assistant-chat-form .assistant-context-chip").text()).toBe("prod / api");
    await wrapper.get(".assistant-suggestion").trigger("click");
    await flushPromises();
    const request = send.mock.calls[0][0];
    expect(request.message).toBe(suggestion.prompt);
    if (suggestion.context) {
      expect(request.context).toEqual(suggestion.context);
      expect(request.title).toBe(suggestion.title);
    } else {
      expect(request).not.toHaveProperty("context");
    }
    wrapper.unmount();
  });

  it("hides loaded suggestions while editing a prepared draft and restores them in a blank chat", async () => {
    const { wrapper, router } = await mountAttachedDrawer("new", [
      { id: "cluster-state", title: "Inspect cluster", prompt: "Check nodes" },
    ]);
    expect(wrapper.get(".assistant-suggestion").text()).toBe("Inspect cluster");
    await openNewAssistantChat(router, "prepared");
    useAssistantStore().prefilledPrompt = { text: "Check usage", context: [serviceA] };
    await flushPromises();
    expect(wrapper.find(".assistant-suggestion").exists()).toBe(false);
    const input = wrapper.get<HTMLTextAreaElement>(".assistant-chat-form textarea");
    await input.setValue("Check CPU over 7d");
    await wrapper.get(".assistant-context-remove").trigger("click");
    expect(wrapper.find(".assistant-suggestion").exists()).toBe(false);
    expect(input.element.value).toBe("Check CPU over 7d");
    await wrapper.get('button[aria-label="New chat"]').trigger("click");
    await flushPromises();
    expect(wrapper.get(".assistant-suggestion").text()).toBe("Inspect cluster");
    wrapper.unmount();
  });

  it("removes a rejected optimistic question with the suggestion's own attachment", async () => {
    const { wrapper } = await mountAttachedDrawer("new", [
      { id: "suggestion", title: "Investigate", prompt: "Check restarts", context: [serviceA] },
    ]);
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockRejectedValue(new ApiError(
      "Invalid attachment at context[0]", 400, { error_code: "invalid_context" },
    ));
    await wrapper.get(".assistant-context-remove").trigger("click");
    await wrapper.get(".assistant-suggestion").trigger("click");
    await flushPromises();
    expect(send.mock.lastCall?.[0]).toMatchObject({ message: "Check restarts", context: [serviceA] });
    expect(wrapper.find(".assistant-chat-message-user").exists()).toBe(false);
    expect(wrapper.text()).toContain("Invalid attachment at context[0]");
    wrapper.unmount();
  });

  it("hides background references under a commit and preserves a dismissed deployment", async () => {
    const { wrapper } = await mountAttachedDrawer();
    const overview = useOverviewStore();
    const id = "550e8400-e29b-41d4-a716-446655440000";
    overview.deploymentDetailsID = id;
    overview.deploymentDetailsModalOpen = true;
    const deployment = mount(AppModal, { props: { open: true, closeLabel: "Close", labelledby: "deployment-details-title" } });
    await flushPromises();
    const chip = ".assistant-chat-form .assistant-context-chip";
    expect(wrapper.get(chip).text()).toContain(id);
    await wrapper.get(chip + " button").trigger("click");
    const commit = mount(AppModal, { props: { open: true, closeLabel: "Close", labelledby: "commit-details-title" } });
    await flushPromises();
    expect(wrapper.find(chip).exists()).toBe(false);
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    await wrapper.get(".assistant-chat-form textarea").setValue("Check this");
    await wrapper.get(".assistant-chat-form").trigger("submit");
    await flushPromises();
    expect(send.mock.calls[0][0]).not.toHaveProperty("context");
    commit.unmount();
    await flushPromises();
    expect(wrapper.find(chip).exists()).toBe(false);
    deployment.unmount();
    overview.closeDeploymentDetailsModal();
    await flushPromises();
    expect(wrapper.find(chip).exists()).toBe(false);
    await wrapper.get('button[aria-label="New chat"]').trigger("click");
    await flushPromises();
    expect(wrapper.get(chip).text()).toBe("prod / api");
    wrapper.unmount();
  });

  it("restores a rejected draft so it can be resent without the attachment", async () => {
    const { wrapper } = await mountAttachedDrawer();
    const send = vi.spyOn(assistantApi, "sendAssistantChat")
      .mockRejectedValueOnce(new ApiError("Invalid attachment", 400, { error_code: "invalid_context" }))
      .mockResolvedValueOnce({ status: "completed", conversation_id: "chat-1", request_id: "request", answer: "OK" });
    const form = wrapper.get(".assistant-chat-form");
    const input = form.get("textarea");
    const draft = "  Check the logs\nand explain the failure  ";
    await input.setValue(draft);
    await form.trigger("submit");
    await flushPromises();
    expect(input.element.value).toBe(draft);
    expect(wrapper.text()).toContain("Invalid attachment");
    expect(wrapper.find(".assistant-chat-message-user").exists()).toBe(false);
    await form.get(".assistant-context-remove").trigger("click");
    await form.trigger("submit");
    await flushPromises();
    expect(send.mock.calls[1][0].message).toBe(draft.trim());
    expect(send.mock.calls[1][0]).not.toHaveProperty("context");
    expect(input.element.value).toBe("");
    wrapper.unmount();
  });

  it("keeps an accepted question when refreshing the chat list returns 400", async () => {
    const { wrapper } = await mountAttachedDrawer("chat-1");
    vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "OK",
    });
    vi.mocked(assistantApi.listAssistantChats).mockRejectedValueOnce(new ApiError("List failed", 400));
    const form = wrapper.get(".assistant-chat-form");
    await form.get("textarea").setValue("Check logs");
    await form.trigger("submit");
    await flushPromises();
    expect(wrapper.get(".assistant-chat-message-user").text()).toContain("Check logs");
    expect(form.get("textarea").element.value).toBe("");
    expect(wrapper.text()).toContain("List failed");
    wrapper.unmount();
  });

  it("sends a searchable action title only when creating the chat", async () => {
    const { wrapper } = await mountAttachedDrawer();
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockResolvedValue({
      status: "completed", conversation_id: "chat-1", request_id: "request", answer: "Test reply",
    });
    const store = useAssistantStore();
    const id = "550e8400-e29b-41d4-a716-446655440000";
    const title = "Investigation · " + id;
    const reference = { type: "alert", params: { alert_id: id } } as const;
    await store.sendMessage("Investigate this alert.", [reference], title);
    expect(send.mock.calls[0][0]).toMatchObject({ title, message: "Investigate this alert.", context: [reference] });
    await store.sendMessage("Continue", [], "Other title");
    expect(send.mock.calls[1][0]).not.toHaveProperty("title");
    wrapper.unmount();
  });

  it("binds a history retry ID to the visible snapshot", async () => {
    const { wrapper } = await mountAttachedDrawer("chats");
    const send = vi.spyOn(assistantApi, "sendAssistantChat").mockRejectedValue(new Error("Network failed"));
    const form = wrapper.get(".assistant-history-form");
    await form.get("textarea").setValue("Check restarts");
    for (let i = 0; i < 2; i++) {
      await form.trigger("submit");
      await flushPromises();
    }
    const first = send.mock.calls[0]?.[0];
    expect(first?.context).toEqual([serviceA]);
    expect(send.mock.calls[1]?.[0].request_id).toBe(first?.request_id);
    await form.get(".assistant-context-remove").trigger("click");
    await form.trigger("submit");
    await flushPromises();
    expect(send.mock.calls[2]?.[0].request_id).not.toBe(first?.request_id);
    expect(send.mock.calls[2]?.[0]).not.toHaveProperty("context");
    wrapper.unmount();
  });
});
