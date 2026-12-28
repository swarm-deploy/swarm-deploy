<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";

import { assistantArtifactQuery, assistantQuery, openNewAssistantChat } from "../../router/assistant";
import { generateAssistantPostmortem, getAssistantSuggestions } from "../../api/assistant";
import { ApiError } from "../../api/client";
import { assistantContextKey, useAssistantContext } from "../../composables/useAssistantContext";
import { useLongPress } from "../../composables/useLongPress";
import { useShare } from "../../composables/useShare";
import { locale, t } from "../../i18n";
import type { AssistantChatSummary, AssistantSelectionOption, AssistantSuggestion } from "../../api/types";
import { useAssistantStore, type AssistantMessage } from "../../stores/assistant";
import { useUIStore } from "../../stores/ui";
import { renderAssistantMarkdown } from "../../utils/assistantMarkdown";
import { escapeHtml } from "../../utils/escape";
import AppCopyButton from "../common/AppCopyButton.vue";
import AssistantActivityList from "./AssistantActivityList.vue";
import AssistantContextChip from "./AssistantContextChip.vue";
import AssistantNavigation from "./AssistantNavigation.vue";
import AssistantArtifacts from "./AssistantArtifacts.vue";
import AssistantArtifactList from "./AssistantArtifactList.vue";
import AssistantChatActionsPopover from "./AssistantChatActionsPopover.vue";
import AssistantChatActionsSheet from "./AssistantChatActionsSheet.vue";
import AssistantPostmortemView from "./AssistantPostmortemView.vue";

const AssistantUsage = defineAsyncComponent(() => import("./AssistantUsage.vue"));
const tokenUsageIconPath = "M4 19V10M10 19V5M16 19v-7M22 19H2";

const uiStore = useUIStore();
const assistantStore = useAssistantStore();
const route = useRoute();
const router = useRouter();
const { visible: pageContext, dismiss: dismissContext } = useAssistantContext();
const { isSupported: shareSupported, share } = useShare();

const manualDraft = ref({ text: "" });
const preparedDraft = computed(() => route.query.assistant === "new" ? assistantStore.prefilledPrompt : null);
const draft = computed(() => preparedDraft.value ?? manualDraft.value);
const inputRef = ref<HTMLTextAreaElement | null>(null);
const historyMessage = ref("");
const historyMessageRef = ref<HTMLTextAreaElement | null>(null);
const historyError = ref("");
const storageUnavailable = ref(false);

function handleStorageError(error: unknown): boolean {
  if (!(error instanceof ApiError) || error.status !== 503 || error.code !== "assistant_storage_unavailable") {
    return false;
  }
  storageUnavailable.value = true;
  return true;
}

const historySending = ref(false);
let historyRequest: { message: string; contextKey: string; id: string } | undefined;
const searchOpen = ref(false);
const searchQuery = ref("");
const searchRef = ref<HTMLInputElement | null>(null);
const searchButtonRef = ref<HTMLButtonElement | null>(null);
const backButtonRef = ref<HTMLButtonElement | null>(null);
const viewportStyle = ref<Record<string, string>>();
const bodyRef = ref<HTMLElement | null>(null);
const pageVisible = ref(document.visibilityState === "visible");
const newReplySequence = ref<number>();
const highlightedReplySequence = ref<number>();
const shareErrorSequence = ref<number>();
let linkedReplyScrollVersion = 0;
const latestReplySequence = computed(
  () => messages.value.filter((message) => message.role === "assistant").at(-1)?.sequence,
);
const suggestions = ref<AssistantSuggestion[]>([]);
let suggestionsGeneration = 0;

const isOpen = computed(() => uiStore.assistantDrawerOpen && assistantStore.enabled);
const messages = computed(() => assistantStore.messages);
const pending = computed(() => assistantStore.pending);
const activeTool = computed(() => assistantStore.activity.find((item) => item.status === "in_progress"));
const currentProgress = computed(() => activeTool.value?.title || assistantStore.progress || t("assistant.analyzing"));
// A question followed by another question has no reply; the last question has none unless a reply is running.
// Client errors are shown as system messages, so they are not marked again.
function replyMissing(index: number): boolean {
  if (messages.value[index]?.role !== "user") {
    return false;
  }
  const next = messages.value[index + 1];
  return next ? next.role === "user" : !pending.value;
}

function selectionResponse(index: number): string | undefined {
  return messages.value.slice(index + 1).find((message) => message.role === "user")?.text;
}

function selectionDisabled(index: number): boolean {
  return pending.value || selectionResponse(index) !== undefined;
}

function selectionSelected(index: number, option: AssistantSelectionOption): boolean {
  return selectionResponse(index) === option.value;
}
const chats = computed(() => assistantStore.chats);
const artifactID = computed(() => typeof route.query.artifact === "string" ? route.query.artifact : "");
const artifactOpen = computed(() => isOpen.value && artifactID.value !== "");
const artifactCatalogOpen = computed(() => isOpen.value && route.query.assistant === "artifacts");
const artifactListOpen = computed(() => artifactCatalogOpen.value && !artifactOpen.value);
const usageOpen = computed(() => isOpen.value && route.query.assistant === "usage" && !artifactOpen.value);
const historyOpen = computed(
  () => assistantStore.historyOpen && !usageOpen.value && !artifactListOpen.value && !artifactOpen.value,
);
const chatOpen = computed(
  () => !historyOpen.value && !usageOpen.value && !artifactListOpen.value && !artifactOpen.value,
);
const visibleContext = computed(() => {
  // The history composer always starts a separate chat.
  if (historyOpen.value) return pageContext.value;
  if (route.query.assistant !== "new") return [];
  if (assistantStore.chatMode === "prepared") return preparedDraft.value?.context ?? [];
  // A rejected first question leaves a validation notice alongside the editable draft.
  return messages.value.some((message) => message.role === "user") ? [] : pageContext.value;
});
function removeDraftContext(index: number) {
  if (preparedDraft.value) preparedDraft.value.context.splice(index, 1);
  else dismissContext();
}
const historyLoading = computed(() => assistantStore.historyLoading);
const usageRoute = computed(() => ({ query: assistantQuery(route.query, "usage"), hash: route.hash }));
const artifactsRoute = computed(() => ({ query: assistantQuery(route.query, "artifacts"), hash: route.hash }));
const actionsChatID = ref("");
const actionsAnchor = ref<HTMLElement | null>(null);
const actionsPopover = ref<InstanceType<typeof AssistantChatActionsPopover> | null>(null);
const actionsSheet = ref<InstanceType<typeof AssistantChatActionsSheet> | null>(null);
const actionsTitleEditing = ref(false);
const shareErrorChatID = ref("");
const postmortemGeneratingChatID = ref("");
const postmortemError = ref("");
const artifactReturnID = ref("");
let artifactFocusObserver: MutationObserver | undefined;
let artifactFocusTimer: number | undefined;
const mobileActionsMedia = window.matchMedia("(max-width: 640px)");
const compactActions = ref(mobileActionsMedia.matches);
const { enabled: touchActions, bindLongPress } = useLongPress(id => openChatActions(id, null));
const mobileActions = computed(() => compactActions.value || touchActions.value);
const selectedActionsChat = computed(() => chats.value.find((chat) => chat.id === actionsChatID.value));
const linkedReplySequence = computed(() => {
  const reply = route.query.reply;
  if (typeof reply !== "string" || !/^\d+$/.test(reply)) return undefined;
  const sequence = Number(reply);
  return Number.isSafeInteger(sequence) ? sequence : undefined;
});

const loadingChatID = ref("");
const existingChatLoading = computed(() => {
  const assistant = typeof route.query.assistant === "string" ? route.query.assistant : "";
  return assistant !== "" && assistant !== "new" && assistant !== "chats" && assistant !== "artifacts" &&
    assistant !== "usage" &&
    (assistantStore.conversationID !== assistant || loadingChatID.value === assistant);
});

const composerDisabled = computed(() => pending.value || existingChatLoading.value);

const emptyChatVisible = computed(
  () => isOpen.value && chatOpen.value && !storageUnavailable.value && !preparedDraft.value &&
    messages.value.length === 0 && !existingChatLoading.value,
);

const currentChatTitle = computed(() => {
  const persisted = chats.value.find((chat) => chat.id === assistantStore.conversationID);
  const title = persisted?.title || assistantStore.conversationTitle;
  if (title) return title;

  const firstUserMessage = messages.value.find((message) => message.role === "user")?.text.trim();
  if (!firstUserMessage) return undefined;

  return firstUserMessage.length > 52 ? `${firstUserMessage.slice(0, 52)}…` : firstUserMessage;
});

const currentChatDateLabel = computed(() => {
  const persisted = chats.value.find((chat) => chat.id === assistantStore.conversationID);
  const createdAt = persisted?.created_at ? new Date(persisted.created_at) : new Date();

  if (Number.isNaN(createdAt.getTime())) {
    return "";
  }

  const now = new Date();
  const isToday =
    createdAt.getFullYear() === now.getFullYear() &&
    createdAt.getMonth() === now.getMonth() &&
    createdAt.getDate() === now.getDate();

  if (isToday) {
    return t('assistant.today');
  }

  const options: Intl.DateTimeFormatOptions = {
    day: "numeric",
    month: "long",
  };
  if (createdAt.getFullYear() !== now.getFullYear()) {
    options.year = "numeric";
  }

  return createdAt.toLocaleDateString(locale(), options);
});

const groupedChats = computed(() => {
  const groups = [
    { label: t('assistant.today'), chats: [] as typeof chats.value },
    { label: t('assistant.lastSevenDays'), chats: [] as typeof chats.value },
    { label: t('assistant.earlier'), chats: [] as typeof chats.value },
  ];

  const now = new Date();
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const day = 24 * 60 * 60 * 1000;
  const query = searchQuery.value.trim().toLocaleLowerCase();

  for (const chat of chats.value) {
    if (query && !chat.title.toLocaleLowerCase().includes(query)) {
      continue;
    }

    const updatedAt = new Date(chat.updated_at).getTime();
    if (Number.isNaN(updatedAt)) {
      groups[2].chats.push(chat);
      continue;
    }

    if (updatedAt >= today) {
      groups[0].chats.push(chat);
    } else if (updatedAt >= today - 6 * day) {
      groups[1].chats.push(chat);
    } else {
      groups[2].chats.push(chat);
    }
  }

  return groups.filter((group) => group.chats.length > 0);
});

watch(
  () => isOpen.value,
  async (opened) => {
    if (!opened) {
      return;
    }

    await nextTick();
    if (chatOpen.value && route.query.assistant !== "chats" && linkedReplySequence.value === undefined) {
      focusComposer();
    }
  },
);

watch(usageOpen, (opened) => {
  if (opened) backButtonRef.value?.focus();
}, { flush: "post" });

watch(isOpen, (opened, _, onCleanup) => {
  const viewport = window.visualViewport;
  if (!opened || !viewport) {
    return;
  }

  function updateViewport() {
    if (viewport && viewport.scale === 1) {
      viewportStyle.value = {
        "--assistant-viewport-top": `${viewport.offsetTop}px`,
        "--assistant-viewport-height": `${viewport.height}px`,
      };
    } else {
      viewportStyle.value = undefined;
    }
  }

  updateViewport();
  viewport.addEventListener("resize", updateViewport);
  viewport.addEventListener("scroll", updateViewport);
  onCleanup(() => {
    viewport.removeEventListener("resize", updateViewport);
    viewport.removeEventListener("scroll", updateViewport);
    viewportStyle.value = undefined;
  });
}, { immediate: true });

watch([historyMessage, historyMessageRef], () => {
  const input = historyMessageRef.value;
  if (input && !window.CSS?.supports("field-sizing", "content")) {
    input.style.height = "auto";
    input.style.height = `${input.scrollHeight + input.offsetHeight - input.clientHeight}px`;
  }
}, { flush: "post" });

watch([isOpen, chatOpen, () => route.query.assistant], () => {
  newReplySequence.value = undefined;
  shareErrorSequence.value = undefined;
});

watch(
  [() => assistantStore.conversationID, messages, () => messages.value.length],
  async ([id, current, length], [previousID, previous, previousLength]) => {
    const body = bodyRef.value;
    if (!body) return;

    const atBottom = body.scrollHeight - body.clientHeight - body.scrollTop <= 1;
    const latest = current.at(-1);
    if (current === previous && id === previousID && length > previousLength && latest?.role === "assistant" && !atBottom) {
      newReplySequence.value = latest.sequence;
    }
    if (id !== previousID || atBottom) {
      const scrollVersion = linkedReplyScrollVersion;
      await nextTick();
      // Opening a linked reply takes priority over an automatic scroll scheduled by this update.
      if (body === bodyRef.value && current === messages.value && scrollVersion === linkedReplyScrollVersion) {
        scrollToBottom(body);
      }
    }
  },
);

watch(isOpen, (opened, _, onCleanup) => {
  if (!opened) return;
  const update = () => { pageVisible.value = document.visibilityState === "visible"; };
  update();
  document.addEventListener("visibilitychange", update);
  onCleanup(() => document.removeEventListener("visibilitychange", update));
}, { immediate: true });

const showingConversationID = computed(() => {
  const id = assistantStore.conversationID;
  return isOpen.value && chatOpen.value && !existingChatLoading.value && route.query.assistant === id ? id : "";
});

watch(
  [bodyRef, isOpen, showingConversationID, linkedReplySequence],
  ([body, opened, id, sequence], [previousBody, wasOpen, previousID, previousSequence], onCleanup) => {
    if (!body || !opened) return;
    const reply = id && sequence !== undefined ? findReply(body, sequence) : null;
    if (reply) {
      linkedReplyScrollVersion++;
      scrollToReply(body, reply);
      highlightedReplySequence.value = sequence;
      const timeout = window.setTimeout(() => { highlightedReplySequence.value = undefined; }, 2000);
      onCleanup(() => {
        window.clearTimeout(timeout);
        highlightedReplySequence.value = undefined;
      });
    } else if (body !== previousBody || !wasOpen || (id && (id !== previousID || sequence !== previousSequence))) {
      scrollToBottom(body);
    }
  },
  { flush: "post" },
);

watch(
  [bodyRef, showingConversationID, latestReplySequence, pageVisible],
  ([body, id, sequence], _, onCleanup) => {
    if (!body || !id || sequence === undefined || !globalThis.IntersectionObserver) return;
    const reply = findReply(body, sequence);
    if (!reply) return;

    let observing = true;
    const observer = new IntersectionObserver(([entry]) => {
      if (!observing || !entry?.isIntersecting || entry.intersectionRatio <= 0 ||
          id !== showingConversationID.value || sequence !== latestReplySequence.value) return;

      if (newReplySequence.value === sequence) newReplySequence.value = undefined;
      if (document.visibilityState === "visible" && assistantStore.unreadReplySequence === sequence) {
        void assistantStore.markReplyRead(id, sequence);
      }
    }, { root: body, threshold: Number.EPSILON });
    observer.observe(reply);
    onCleanup(() => {
      observing = false;
      observer.disconnect();
    });
  },
  { flush: "post" },
);

watch(
  emptyChatVisible,
  async (visible) => {
    const generation = ++suggestionsGeneration;
    suggestions.value = [];
    if (!visible) {
      return;
    }

    try {
      const response = await getAssistantSuggestions();
      if (generation === suggestionsGeneration && emptyChatVisible.value) {
        suggestions.value = response.suggestions || [];
      }
    } catch (error) {
      // Suggestions are optional. Only a storage outage disables the composer.
      if (generation === suggestionsGeneration && emptyChatVisible.value) handleStorageError(error);
    }
  },
  { immediate: true },
);

function scrollToBottom(body: HTMLElement) {
  body.scrollTop = body.scrollHeight;
}

function focusComposer() {
  if (!window.matchMedia("(pointer: coarse)").matches) {
    inputRef.value?.focus();
  }
}

function findReply(body: HTMLElement, sequence: number) {
  return body.querySelector<HTMLElement>(`[data-reply-sequence="${sequence}"]`);
}

function scrollToReply(body: HTMLElement, reply: HTMLElement) {
  body.scrollTop += reply.getBoundingClientRect().top - body.getBoundingClientRect().top;
}

function scrollToNewReply() {
  const body = bodyRef.value;
  const sequence = newReplySequence.value;
  if (!body || sequence === undefined) return;
  const reply = findReply(body, sequence);
  if (reply) scrollToReply(body, reply);
}

async function shareReply(message: AssistantMessage) {
  const conversationID = assistantStore.conversationID;
  const sequence = message.sequence;
  if (!conversationID || sequence === undefined) return;

  shareErrorSequence.value = undefined;
  const { href } = router.resolve({ name: "overview", query: { assistant: conversationID, reply: sequence } });
  try {
    await share({
      title: currentChatTitle.value,
      text: message.text,
      url: new URL(href, window.location.origin).href,
    });
  } catch {
    if (isOpen.value && chatOpen.value && assistantStore.conversationID === conversationID) {
      shareErrorSequence.value = sequence;
    }
  }
}

function updateMobileActions(event: MediaQueryListEvent): void {
  compactActions.value = event.matches;
}

function closeChatActions(): void {
  const trigger = actionsAnchor.value;
  actionsAnchor.value = null;
  actionsChatID.value = "";
  actionsTitleEditing.value = false;
  shareErrorChatID.value = "";
  postmortemError.value = "";
  if (trigger?.isConnected) void nextTick(() => trigger.isConnected && trigger.focus());
}

function cancelActionsTitleEditing(): void {
  (mobileActions.value ? actionsSheet.value : actionsPopover.value)?.cancelTitleEditing();
}

const removeActionsNavigationGuard = router.beforeEach(() => {
  if (!actionsTitleEditing.value) return true;
  cancelActionsTitleEditing();
  return false;
});

function toggleChatActions(chatID: string, event: MouseEvent): void {
  if (actionsChatID.value === chatID) {
    closeChatActions();
    return;
  }
  openChatActions(chatID, event.currentTarget as HTMLElement);
}

function openChatActions(chatID: string, trigger: HTMLElement | null): void {
  actionsAnchor.value = trigger;
  actionsChatID.value = chatID;
  shareErrorChatID.value = "";
  postmortemError.value = "";
}

async function shareChat(): Promise<void> {
  const chat = selectedActionsChat.value;
  if (!chat) return;

  shareErrorChatID.value = "";
  const { href } = router.resolve({ name: "overview", query: { assistant: chat.id } });
  try {
    await share({
      title: chat.title,
      url: new URL(href, window.location.origin).href,
    });
    closeChatActions();
  } catch {
    if (actionsChatID.value === chat.id) shareErrorChatID.value = chat.id;
  }
}

async function openHistory() {
  await router.push({ query: assistantQuery(route.query, "chats"), hash: route.hash });
}

async function openChat(chatID: string) {
  if (pending.value && assistantStore.conversationID !== chatID) {
    return;
  }

  closeChatActions();
  await router.push({ query: assistantQuery(route.query, chatID), hash: route.hash });
}

async function openArtifact(artifact: string, sourceChatID?: string) {
  artifactReturnID.value = artifact;
  const query = sourceChatID ? assistantQuery(route.query, sourceChatID) : route.query;
  await router.push({ query: assistantArtifactQuery(query, artifact), hash: route.hash });
}

async function closeArtifact() {
  await router.push({ query: assistantArtifactQuery(route.query), hash: route.hash });
}

async function generatePostmortem(): Promise<void> {
  const chat = selectedActionsChat.value;
  if (!chat?.incident_investigation || postmortemGeneratingChatID.value) return;

  postmortemError.value = "";
  postmortemGeneratingChatID.value = chat.id;
  try {
    const result = await generateAssistantPostmortem(chat.id);
    await assistantStore.loadChats(false);
    await assistantStore.refreshChat(chat.id);
    closeChatActions();
    await openArtifact(result.id, chat.id);
  } catch (reason) {
    if (actionsChatID.value === chat.id) {
      postmortemError.value = reason instanceof Error && reason.message
        ? reason.message
        : t('assistant.generatePostmortemFailed');
    }
  } finally {
    postmortemGeneratingChatID.value = "";
  }
}

async function newChat() {
  if (pending.value) {
    return;
  }

  await openNewAssistantChat(router, "empty");
}

async function closeDrawer() {
  closeChatActions();
  uiStore.closeAssistantDrawer();
  await router.push({ query: assistantQuery(route.query), hash: route.hash });
}

async function toggleSearch() {
  searchOpen.value = !searchOpen.value;
  searchQuery.value = "";
  closeChatActions();
  await nextTick();
  if (searchOpen.value) {
    searchRef.value?.focus();
  } else {
    searchButtonRef.value?.focus();
  }
}

function clearSearch() {
  searchQuery.value = "";
  searchRef.value?.focus();
}

onMounted(() => mobileActionsMedia.addEventListener?.("change", updateMobileActions));
onBeforeUnmount(() => {
  mobileActionsMedia.removeEventListener?.("change", updateMobileActions);
  removeActionsNavigationGuard();
  artifactFocusObserver?.disconnect();
  window.clearTimeout(artifactFocusTimer);
});

watch([isOpen, historyOpen, searchOpen], ([opened, history, search]) => {
  if (!opened || !history || search) closeChatActions();
});

watch(() => route.fullPath, () => {
  closeChatActions();
});
watch(mobileActions, closeChatActions);

watch(artifactOpen, async (opened, wasOpen) => {
  artifactFocusObserver?.disconnect();
  window.clearTimeout(artifactFocusTimer);
  if (opened) {
    artifactReturnID.value = artifactID.value;
    return;
  }
  if (!wasOpen || !artifactReturnID.value) return;
  await nextTick();
  const restore = () => {
    const target = [...document.querySelectorAll<HTMLElement>("[data-assistant-artifact-id]")]
      .find((element) => element.dataset.assistantArtifactId === artifactReturnID.value);
    if (!target?.isConnected) return false;
    target.focus();
    artifactReturnID.value = "";
    artifactFocusObserver?.disconnect();
    window.clearTimeout(artifactFocusTimer);
    return true;
  };
  if (restore()) return;
  artifactFocusObserver = new MutationObserver(restore);
  artifactFocusObserver.observe(document.body, { childList: true, subtree: true });
  artifactFocusTimer = window.setTimeout(() => {
    artifactFocusObserver?.disconnect();
    artifactReturnID.value = "";
  }, 2000);
}, { flush: "post" });

function handleEscape() {
  if (artifactOpen.value) {
    void closeArtifact();
  } else if (searchOpen.value) {
    void toggleSearch();
  } else {
    void closeDrawer();
  }
}

watch(
  () => route.query.assistant,
  async (assistant, _, onCleanup) => {
    const value = typeof assistant === "string" ? assistant : "";
    storageUnavailable.value = false;

    if (value !== "chats") {
      searchOpen.value = false;
      searchQuery.value = "";
    }

    if (!value) {
      uiStore.closeAssistantDrawer();
      return;
    }

    uiStore.openAssistantDrawer();

    if (value === "usage" || value === "artifacts") return;

    if (value === "chats") {
      historyError.value = "";
      let current = true;
      onCleanup(() => { current = false; });
      try {
        if (!assistantStore.historyOpen) {
          await assistantStore.toggleHistory();
        } else {
          await assistantStore.loadChats();
        }
      } catch (error) {
        if (current && !handleStorageError(error)) {
          historyError.value = error instanceof Error ? error.message : t("assistant.unexpectedError");
        }
      }
      return;
    }

    if (value === "new") {
      assistantStore.newChat();
      assistantStore.historyOpen = false;
      return;
    }

    // An unread row may refer to a newer answer generated while this chat was cached.
    const unreadInList = historyOpen.value && !pending.value && chats.value.some((chat) => chat.id === value && chat.unread);
    if (assistantStore.conversationID === value && !assistantStore.chatHistoryStale && !unreadInList) {
      assistantStore.historyOpen = false;
    } else {
      const controller = new AbortController();
      loadingChatID.value = value;
      onCleanup(() => {
        controller.abort();
        loadingChatID.value = "";
      });
      try {
        await assistantStore.openChat(value, controller.signal);
      } catch (error) {
        if (!controller.signal.aborted && !handleStorageError(error)) throw error;
      } finally {
        if (!controller.signal.aborted) loadingChatID.value = "";
      }
    }
  },
  { immediate: true },
);

// Contextual actions may prefill a new chat without sending a request.
watch(preparedDraft, (prompt) => {
  if (!prompt) return;
  manualDraft.value.text = "";
  void nextTick(() => inputRef.value?.focus());
}, { immediate: true });

async function submitHistoryMessage() {
  const message = historyMessage.value.trim();
  if (!message || historySending.value || composerDisabled.value) {
    return;
  }

  const references = visibleContext.value;
  const contextKey = JSON.stringify(references.map(assistantContextKey));
  historyError.value = "";
  // Reuse the request ID when a transport error leaves the outcome unknown.
  if (historyRequest?.message !== message || historyRequest.contextKey !== contextKey) {
    historyRequest = {
      message,
      contextKey,
      id: crypto.getRandomValues(new Uint32Array(4)).join("-"),
    };
  }

  try {
    historySending.value = true;
    const origin = router.currentRoute.value;
    const response = await assistantStore.createChat(message, historyRequest.id, references);
    historyRequest = undefined;
    if (!response.conversation_id || response.status === "disabled") {
      historyError.value = response.error_message || t('assistant.startChatFailed');
      return;
    }
    historyMessage.value = "";
    if (router.currentRoute.value === origin) {
      assistantStore.openCreatedChat(message, response, references);
      await router.push({ query: assistantQuery(route.query, response.conversation_id), hash: route.hash });
    } else if (historyOpen.value) {
      await assistantStore.loadChats();
    }
  } catch (error) {
    if (error instanceof ApiError && error.status === 400) historyRequest = undefined;
    if (!handleStorageError(error)) {
      historyError.value = error instanceof Error ? error.message : t('assistant.startChatFailed');
    }
  } finally {
    historySending.value = false;
  }
}

watch(
  () => assistantStore.conversationID,
  (conversationID, previousID) => {
    if (conversationID && !previousID && pending.value && route.query.assistant === "new") {
      void router.replace({ query: assistantQuery(route.query, conversationID), hash: route.hash });
    }
  },
);

async function submitMessage() {
  const original = draft.value.text;
  const text = original.trim();
  if (!text || composerDisabled.value) {
    return;
  }

  const references = visibleContext.value;
  manualDraft.value.text = "";
  const result = await assistantStore.sendMessage(text, references);
  if (result === "invalid_request" && !draft.value.text) manualDraft.value.text = original;
  await nextTick();
  focusComposer();
}

async function submitSuggestion(suggestion: AssistantSuggestion) {
  if (composerDisabled.value || preparedDraft.value) return;

  // A suggestion owns its target even when the composer shows a different page.
  const title = suggestion.context?.length ? Array.from(suggestion.title).slice(0, 60).join("") : undefined;
  await assistantStore.sendMessage(suggestion.prompt, suggestion.context ?? [], title);
  await nextTick();
  focusComposer();
}

async function submitSelection(index: number, option: AssistantSelectionOption) {
  if (selectionDisabled(index)) {
    return;
  }

  const question = messages.value.slice(0, index).reverse().find((message) => message.role === "user");
  await assistantStore.sendMessage(option.value, question?.context ?? []);
  await nextTick();
  focusComposer();
}

function renderMessageText(role: string, text: string): string {
  if (role === "assistant") {
    return renderAssistantMarkdown(text);
  }

  return `<p class="assistant-chat-text">${escapeHtml(text)}</p>`;
}
</script>

<template>
  <div
    class="assistant-drawer-layer"
    :class="{ open: isOpen, pinned: uiStore.assistantPinned }"
    :style="viewportStyle"
    @keydown.esc.prevent="handleEscape"
  >
    <div class="assistant-drawer-overlay" @click="closeDrawer" />
    <section class="assistant-drawer" :aria-label="t('assistant.drawer')" :inert="!isOpen">
      <header v-if="!artifactOpen" class="assistant-drawer-header">
        <template v-if="historyOpen">
          <div v-if="searchOpen" class="assistant-history-search">
            <input
              ref="searchRef"
              :value="searchQuery"
              @input="searchQuery = ($event.target as HTMLInputElement).value"
              type="search"
              :placeholder="t('assistant.searchChats')"
              :aria-label="t('assistant.searchChats')"
            />
            <button
              v-if="searchQuery"
              type="button"
              class="assistant-icon-button"
              :aria-label="t('assistant.clearSearch')"
              :title="t('assistant.clearSearch')"
              @click="clearSearch"
            >
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="M6 6l12 12M18 6 6 18" />
              </svg>
            </button>
          </div>
          <div v-else class="assistant-header-identity">
            <span class="assistant-avatar" aria-hidden="true">AI</span>
            <div class="assistant-header-copy">
              <h2>{{ t('assistant.name') }}</h2>
              <span>Swarm Deploy</span>
            </div>
          </div>
        </template>

        <template v-else>
          <div class="assistant-chat-heading">
            <button
              ref="backButtonRef"
              type="button"
              class="assistant-icon-button"
              :aria-label="t('assistant.backToChats')"
              :title="t('assistant.backToChats')"
              @click="openHistory"
            >
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="m15 18-6-6 6-6" />
              </svg>
            </button>
            <h2 v-if="usageOpen" id="assistant-usage-title" class="assistant-chat-title">{{ t('assistant.usage') }}</h2>
            <h2 v-else-if="artifactListOpen" id="assistant-artifacts-title" class="assistant-chat-title">
              {{ t('assistant.artifacts') }}
            </h2>
            <template v-else>
              <span class="assistant-avatar assistant-avatar-small" aria-hidden="true">AI</span>
              <h2 class="assistant-chat-title" :title="currentChatTitle">{{ currentChatTitle || t('assistant.newChat') }}</h2>
              <svg
                v-if="assistantStore.readOnly"
                class="assistant-read-only-icon"
                viewBox="0 0 24 24"
                role="img"
                :aria-label="t('assistant.readOnly')"
              >
                <rect x="6" y="10" width="12" height="10" rx="2" />
                <path d="M8.5 10V7.5a3.5 3.5 0 0 1 7 0V10" />
              </svg>
            </template>
          </div>
        </template>

        <div class="assistant-drawer-actions">
          <button
            v-if="historyOpen && !storageUnavailable"
            ref="searchButtonRef"
            type="button"
            class="assistant-icon-button assistant-search-button"
            :aria-expanded="searchOpen"
            :aria-label="searchOpen ? t('assistant.closeSearch') : t('assistant.searchChats')"
            :title="searchOpen ? t('assistant.closeSearch') : t('assistant.searchChats')"
            @click="toggleSearch"
          >
            <svg v-if="searchOpen" viewBox="0 0 24 24" aria-hidden="true">
              <path d="m15 18-6-6 6-6" />
            </svg>
            <svg v-else viewBox="0 0 24 24" aria-hidden="true">
              <circle cx="10.5" cy="10.5" r="5.5" />
              <path d="m15 15 4 4" />
            </svg>
          </button>
          <RouterLink
            v-if="historyOpen && !storageUnavailable"
            :to="artifactsRoute"
            class="assistant-icon-button"
            :aria-label="t('assistant.artifacts')"
            :title="t('assistant.artifacts')"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M7 3h7l4 4v14H7z" />
              <path d="M14 3v5h5M10 12h5M10 16h5" />
            </svg>
          </RouterLink>
          <RouterLink
            v-if="historyOpen && !storageUnavailable"
            :to="usageRoute"
            class="assistant-icon-button"
            :aria-label="t('assistant.assistantUsage')"
            :title="t('assistant.usage')"
          >
            <svg class="assistant-usage-icon" viewBox="0 0 24 24" aria-hidden="true">
              <path :d="tokenUsageIconPath" />
            </svg>
          </RouterLink>
          <button
            v-if="chatOpen && !storageUnavailable"
            type="button"
            class="assistant-icon-button"
            :aria-label="t('assistant.newChat')"
            :title="t('assistant.newChat')"
            :disabled="pending"
            @click="newChat"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M12 5v14M5 12h14" />
            </svg>
          </button>
          <button
            type="button"
            class="assistant-icon-button assistant-pin-button"
            :class="{ active: uiStore.assistantPinned }"
            :aria-pressed="uiStore.assistantPinned"
            :aria-label="uiStore.assistantPinned ? t('assistant.unpin') : t('assistant.pin')"
            :title="uiStore.assistantPinned ? t('assistant.overlayMode') : t('assistant.keepOpen')"
            @click="uiStore.toggleAssistantPinned"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M9 3h6l-1 5 3 3v2H7v-2l3-3-1-5Z" />
              <path d="M12 13v8" />
            </svg>
          </button>
          <button type="button" class="assistant-icon-button" :aria-label="t('assistant.close')" :title="t('common.close')" @click="closeDrawer">
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M6 6l12 12M18 6 6 18" />
            </svg>
          </button>
        </div>
      </header>

      <!-- Keep the catalog mounted during artifact viewing to preserve pagination and scroll. -->
      <AssistantArtifactList
        v-if="artifactCatalogOpen"
        v-show="artifactListOpen"
        class="assistant-drawer-body"
        @open-artifact="openArtifact"
        @open-chat="openChat"
      />
      <AssistantPostmortemView
        v-if="artifactOpen"
        :artifact-id="artifactID"
        @back="closeArtifact"
        @open-chat="openChat"
      >
        <template #drawerActions>
          <button
            type="button"
            class="assistant-icon-button assistant-pin-button"
            :class="{ active: uiStore.assistantPinned }"
            :aria-pressed="uiStore.assistantPinned"
            :aria-label="uiStore.assistantPinned ? t('assistant.unpin') : t('assistant.pin')"
            :title="uiStore.assistantPinned ? t('assistant.overlayMode') : t('assistant.keepOpen')"
            @click="uiStore.toggleAssistantPinned"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M9 3h6l-1 5 3 3v2H7v-2l3-3-1-5Z" />
              <path d="M12 13v8" />
            </svg>
          </button>
          <button
            type="button"
            class="assistant-icon-button"
            :aria-label="t('assistant.close')"
            :title="t('common.close')"
            @click="closeDrawer"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M6 6l12 12M18 6 6 18" /></svg>
          </button>
        </template>
      </AssistantPostmortemView>
      <AssistantUsage v-else-if="usageOpen" class="assistant-drawer-body" />
      <div v-else-if="storageUnavailable" class="assistant-drawer-body" role="alert">
        {{ t('assistant.storageUnavailable') }}
      </div>
      <div v-else-if="historyOpen" class="assistant-history">
        <button
          type="button"
          class="assistant-new-chat-row"
          :disabled="pending"
          @click="newChat"
        >
          <span class="assistant-new-chat-icon" aria-hidden="true">
            <svg viewBox="0 0 24 24">
              <path d="M12 5v14M5 12h14" />
            </svg>
          </span>
          <span>{{ t('assistant.newChat') }}</span>
        </button>

        <p v-if="historyLoading" class="assistant-history-empty">{{ t('assistant.loadingChats') }}</p>
        <p v-else-if="groupedChats.length === 0" class="assistant-history-empty">
          {{ searchQuery.trim() ? t('assistant.noMatchingChats') : t('assistant.noPreviousChats') }}
        </p>

        <section v-for="group in groupedChats" v-else :key="group.label" class="assistant-history-group">
          <h3>{{ group.label }}</h3>
          <div
            v-for="chat in group.chats"
            :key="chat.id"
            class="assistant-history-item"
          >
            <button
              type="button"
              class="assistant-history-open"
              v-bind="bindLongPress(chat.id)"
              :title="chat.title"
              :aria-label="chat.unread ? t('assistant.unreadChat', { title: chat.title }) : undefined"
              @click="openChat(chat.id)"
            >
              <span v-if="chat.unread" class="assistant-history-unread-dot" aria-hidden="true" />
              <span class="assistant-history-title" :class="{ unread: chat.unread }">{{ chat.title }}</span>
            </button>
            <AssistantArtifacts
              v-if="chat.primary_artifact"
              :artifacts="[chat.primary_artifact]"
              compact
              @open-artifact="openArtifact($event, chat.id)"
            />
            <button
              type="button"
              class="assistant-history-actions-trigger"
              :class="{ active: actionsChatID === chat.id }"
              :aria-expanded="actionsChatID === chat.id"
              aria-haspopup="dialog"
              :aria-label="t('assistant.chatActions', { title: chat.title })"
              @click.stop="toggleChatActions(chat.id, $event)"
            >
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <circle cx="5" cy="12" r="1.7" />
                <circle cx="12" cy="12" r="1.7" />
                <circle cx="19" cy="12" r="1.7" />
              </svg>
            </button>
          </div>
        </section>
      </div>

      <div
        v-else-if="chatOpen"
        ref="bodyRef"
        class="assistant-drawer-body"
      >
        <div v-if="messages.length === 0 && !existingChatLoading" class="assistant-empty-state">
          <span class="assistant-avatar" aria-hidden="true">AI</span>
          <strong>{{ t('assistant.howCanIHelp') }}</strong>
          <span>{{ t('assistant.emptyHint') }}</span>
          <div v-if="suggestions.length > 0" class="assistant-suggestions" :aria-label="t('assistant.suggestions')">
            <button
              v-for="suggestion in suggestions"
              :key="suggestion.id"
              type="button"
              class="assistant-suggestion"
              :disabled="pending"
              @click="submitSuggestion(suggestion)"
            >
              <span>{{ suggestion.title }}</span>
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="m9 18 6-6-6-6" />
              </svg>
            </button>
          </div>
        </div>

        <div v-else class="assistant-chat-list">
          <div v-if="currentChatDateLabel" class="assistant-chat-date">{{ currentChatDateLabel }}</div>
          <template v-for="(message, index) in messages" :key="`${assistantStore.conversationID}-${message.role}-${message.sequence ?? index}`">
            <article
              class="assistant-chat-message"
              :class="[
                `assistant-chat-message-${message.role}`,
                { 'assistant-chat-message-highlighted': message.role === 'assistant' &&
                  highlightedReplySequence !== undefined && highlightedReplySequence === message.sequence },
              ]"
            >
              <div
                class="assistant-chat-markdown"
                :data-reply-sequence="message.role === 'assistant' ? message.sequence : undefined"
                v-html="renderMessageText(message.role, message.text)"
              />
              <div v-if="message.role === 'user' && message.context?.length" class="assistant-message-context">
                <AssistantContextChip v-for="reference in message.context" :key="assistantContextKey(reference)"
                  :reference="reference" />
              </div>
              <AssistantNavigation
                v-if="isOpen && message.role === 'assistant' && message.navigation?.length"
                :key="assistantStore.conversationID"
                :items="message.navigation"
              />
              <AssistantArtifacts
                v-if="message.artifacts?.length"
                :artifacts="message.artifacts"
                @open-artifact="openArtifact($event, assistantStore.conversationID)"
              />
              <div
                v-if="message.selection?.options.length"
                class="assistant-selection"
                role="group"
                :aria-label="t('assistant.responseOptions')"
              >
                <button
                  v-for="option in message.selection.options"
                  :key="option.value"
                  type="button"
                  class="assistant-selection-option"
                  :class="{ selected: selectionSelected(index, option) }"
                  :disabled="selectionDisabled(index)"
                  @click="submitSelection(index, option)"
                >
                  <strong>{{ option.label }}</strong>
                  <span v-if="option.description">{{ option.description }}</span>
                </button>
              </div>
              <div v-if="message.role === 'assistant'" class="assistant-reply-actions">
                <AppCopyButton :value="message.text" :label="t('assistant.copyReply')" color="var(--muted)" />
                <button
                  v-if="shareSupported && !existingChatLoading && assistantStore.conversationID && message.sequence !== undefined"
                  type="button"
                  class="assistant-icon-button assistant-share-button"
                  :aria-label="t('assistant.shareReply')"
                  :title="t('assistant.shareReply')"
                  @click="shareReply(message)"
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <circle cx="18" cy="5" r="3" />
                    <circle cx="6" cy="12" r="3" />
                    <circle cx="18" cy="19" r="3" />
                    <path d="m8.6 10.5 6.8-4m-6.8 7 6.8 4" />
                  </svg>
                </button>
              </div>
              <p
                v-if="message.role === 'assistant' && shareErrorSequence !== undefined && shareErrorSequence === message.sequence"
                class="assistant-share-error"
                role="alert"
              >
                {{ t('assistant.shareFailed') }}
              </p>
              <AssistantActivityList v-if="message.activity?.length" :items="message.activity" />
            </article>
            <article v-if="replyMissing(index)" class="assistant-chat-message assistant-chat-message-system">
              <p class="assistant-chat-text">{{ t('assistant.noReply') }}</p>
            </article>
          </template>
          <AssistantActivityList
            v-if="pending"
            :key="assistantStore.activeRequestID"
            :items="assistantStore.activity"
            :progress="currentProgress"
          />
        </div>
      </div>

      <form
        v-if="historyOpen && !searchOpen && !storageUnavailable"
        class="assistant-history-form"
        :aria-busy="historySending"
        @submit.prevent="submitHistoryMessage"
      >
        <p v-if="historyError" class="assistant-history-error" role="alert">{{ historyError }}</p>
        <div class="assistant-composer">
          <textarea
            ref="historyMessageRef"
            :value="historyMessage"
            rows="1"
            :placeholder="t('assistant.placeholder')"
            :aria-label="t('assistant.ask')"
            :readonly="composerDisabled || historySending"
            @input="historyMessage = ($event.target as HTMLTextAreaElement).value; historyError = ''"
          />
          <div v-if="visibleContext.length" class="assistant-composer-context">
            <AssistantContextChip v-for="reference in visibleContext" :key="assistantContextKey(reference)"
              :reference="reference" removable @remove="dismissContext" />
          </div>
          <button
            v-if="historyMessage.trim()"
            class="assistant-send-button"
            type="submit"
            :aria-label="historySending ? t('assistant.sending') : t('assistant.send')"
            :disabled="composerDisabled || historySending"
          >
            <span v-if="historySending" class="assistant-activity-spinner" aria-hidden="true" />
            <svg v-else viewBox="0 0 24 24" aria-hidden="true">
              <path d="M12 19V5M6 11l6-6 6 6" />
            </svg>
          </button>
        </div>
      </form>

      <form v-if="chatOpen && !storageUnavailable" class="assistant-chat-form" @submit.prevent="submitMessage">
        <button
          v-if="newReplySequence !== undefined && showingConversationID"
          type="button"
          class="assistant-new-reply"
          @click="scrollToNewReply"
        >
          {{ t('assistant.newReply') }}
        </button>
        <div v-if="assistantStore.readOnly" class="assistant-read-only-notice" role="status">
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <rect x="6" y="10" width="12" height="10" rx="2" />
            <path d="M8.5 10V7.5a3.5 3.5 0 0 1 7 0V10" />
          </svg>
          <span>{{ t('assistant.readOnlyHint') }}</span>
        </div>
        <div class="assistant-composer">
          <textarea
            ref="inputRef"
            :value="draft.text"
            @input="draft.text = ($event.target as HTMLTextAreaElement).value"
            rows="1"
            :placeholder="t('assistant.placeholder')"
            :aria-label="t('assistant.ask')"
            :disabled="existingChatLoading"
          />
          <div v-if="visibleContext.length" class="assistant-composer-context">
            <AssistantContextChip v-for="(reference, index) in visibleContext" :key="assistantContextKey(reference)"
              :reference="reference" removable @remove="removeDraftContext(index)" />
          </div>
          <button
            v-if="pending && assistantStore.cancellable"
            id="assistant-chat-stop"
            class="assistant-send-button"
            type="button"
            :aria-label="t('assistant.stop')"
            :title="t('assistant.stop')"
            :disabled="assistantStore.stopping"
            @click="assistantStore.stopGeneration()"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <rect x="6" y="6" width="12" height="12" rx="1" fill="currentColor" />
            </svg>
          </button>
          <button
            v-else-if="!pending && draft.text.trim()"
            id="assistant-chat-send"
            class="assistant-send-button"
            type="submit"
            :aria-label="t('assistant.send')"
            :disabled="composerDisabled"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true">
              <path d="M12 19V5M6 11l6-6 6 6" />
            </svg>
          </button>
        </div>
      </form>
    </section>

    <AssistantChatActionsPopover
      v-if="selectedActionsChat && !mobileActions"
      ref="actionsPopover"
      open
      :chat="selectedActionsChat"
      :anchor="actionsAnchor"
      :share-supported="shareSupported"
      :share-failed="shareErrorChatID === selectedActionsChat.id"
      :generating-postmortem="postmortemGeneratingChatID === selectedActionsChat.id"
      :postmortem-error="postmortemError"
      @close="closeChatActions"
      @editing-change="actionsTitleEditing = $event"
      @share="shareChat"
      @generate-postmortem="generatePostmortem"
    />
    <AssistantChatActionsSheet
      v-if="selectedActionsChat && mobileActions"
      :opened-by-hold="!actionsAnchor"
      ref="actionsSheet"
      :chat="selectedActionsChat"
      :share-supported="shareSupported"
      :share-failed="shareErrorChatID === selectedActionsChat.id"
      :generating-postmortem="postmortemGeneratingChatID === selectedActionsChat.id"
      :postmortem-error="postmortemError"
      @close="closeChatActions"
      @editing-change="actionsTitleEditing = $event"
      @share="shareChat"
      @generate-postmortem="generatePostmortem"
    />
  </div>
</template>
