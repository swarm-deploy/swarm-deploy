import { defineStore } from "pinia";

import {
  cancelAssistantChat,
  getAssistantChat,
  listAssistantChats,
  markAssistantChatRead,
  renameAssistantChat,
  sendAssistantChat,
} from "../api/assistant";
import { ApiError } from "../api/client";
import type {
  AssistantActivity,
  AssistantChatRequest,
  AssistantChatResponse,
  AssistantChatSummary,
  AssistantArtifact,
  AssistantNavigation,
  AssistantSelection,
  AssistantMessageContext,
} from "../api/types";
import { t } from "../i18n";
import { useUIStore } from "./ui";

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms);
  });
}

function copyContext(context: readonly AssistantMessageContext[]): AssistantMessageContext[] | undefined {
  if (!context.length) return undefined;
  return context.map((item) => Object.assign({}, item, { params: { ...item.params } }));
}

export type AssistantChatMode = "empty" | "prepared";
export type AssistantMessageRole = "user" | "assistant" | "system";

export interface AssistantMessage {
  role: AssistantMessageRole;
  text: string;
  context?: AssistantMessageContext[];
  activity?: AssistantActivity[];
  selection?: AssistantSelection;
  sequence?: number;
  artifacts?: AssistantArtifact[];
  navigation?: AssistantNavigation[];
}

interface AssistantState {
  enabled: boolean;
  prefilledPrompt: { text: string; context: AssistantMessageContext[] } | null;
  chatMode: AssistantChatMode;
  pending: boolean;
  cancellable: boolean;
  stopping: boolean;
  conversationID: string;
  readOnly: boolean;
  conversationTitle: string;
  activeRequestID: string;
  activity: AssistantActivity[];
  progress: string;
  messages: AssistantMessage[];
  chats: AssistantChatSummary[];
  historyOpen: boolean;
  historyLoading: boolean;
  chatGeneration: number;
  listGeneration: number;
  unreadReplySequence?: number;
  readRequests: Set<string>;
  chatHistoryStale: boolean;
}

export const useAssistantStore = defineStore("assistant", {
  state: (): AssistantState => ({
    enabled: true,
    prefilledPrompt: null,
    chatMode: "empty",
    pending: false,
    cancellable: false,
    stopping: false,
    conversationID: "",
    readOnly: false,
    conversationTitle: "",
    activeRequestID: "",
    activity: [],
    progress: "",
    messages: [],
    chats: [],
    historyOpen: false,
    historyLoading: false,
    chatGeneration: 0,
    listGeneration: 0,
    unreadReplySequence: undefined,
    readRequests: new Set(),
    chatHistoryStale: false,
  }),
  actions: {
    setEnabled(enabled: boolean) {
      this.enabled = enabled;
      if (!enabled) {
        const uiStore = useUIStore();
        uiStore.closeAssistantDrawer();
      }
    },
    pushMessage(role: AssistantMessageRole, text: string, details?: Omit<AssistantMessage, "role" | "text">) {
      this.messages.push({ role, text, ...details });
    },
    async requestAssistant(payload: AssistantChatRequest): Promise<AssistantChatResponse> {
      return sendAssistantChat(payload);
    },
    async loadChats(showLoading = true) {
      const generation = ++this.listGeneration;
      this.historyLoading = showLoading;
      try {
        const response = await listAssistantChats();
        if (generation === this.listGeneration) {
          this.chats = response.chats || [];
        }
      } finally {
        if (generation === this.listGeneration) {
          this.historyLoading = false;
        }
      }
    },
    async markReplyRead(conversationID: string, sequence: number) {
      const key = JSON.stringify([conversationID, sequence]);
      if (this.readRequests.has(key)) return;
      this.readRequests.add(key);
      try {
        await markAssistantChatRead(conversationID, sequence);
        if (this.conversationID === conversationID && this.unreadReplySequence === sequence) {
          this.unreadReplySequence = undefined;
        }
        // The server can ignore a stale acknowledgement. Refresh instead of clearing the dot locally.
        if (this.historyOpen) await this.loadChats(false);
      } catch {
        // Keep the reply eligible for acknowledgement on the next visibility change.
      } finally {
        this.readRequests.delete(key);
      }
    },
    async renameChat(conversationID: string, title: string): Promise<string> {
      const response = await renameAssistantChat(conversationID, title);
      const chat = this.chats.find((item) => item.id === conversationID);
      if (chat) chat.title = response.title;
      if (this.conversationID === conversationID) this.conversationTitle = response.title;
      return response.title;
    },
    async toggleHistory() {
      this.historyOpen = !this.historyOpen;
      if (this.historyOpen) {
        await this.loadChats();
      }
    },
    // Starts a new chat selection. Results of older loads and polls are ignored, so they never reach another chat.
    beginChatGeneration(): number {
      this.cancellable = false;
      this.stopping = false;
      this.chatGeneration += 1;
      return this.chatGeneration;
    },
    isCurrentChat(generation: number): boolean {
      return generation === this.chatGeneration;
    },
    newChat() {
      this.beginChatGeneration();
      this.chatMode = "empty";
      this.prefilledPrompt = null;
      this.pending = false;
      this.chatHistoryStale = false;
      this.conversationID = "";
      this.readOnly = false;
      this.conversationTitle = "";
      this.activeRequestID = "";
      this.clearActivity();
      this.messages = [];
      this.unreadReplySequence = undefined;
      this.historyOpen = false;
    },
    async openChat(conversationID: string, signal?: AbortSignal) {
      // Selection takes effect even when the history read is slower than the previous chat's response.
      this.beginChatGeneration();
      if (this.pending) {
        this.chatHistoryStale = true;
        this.pending = false;
        this.activeRequestID = "";
        this.clearActivity();
      }
      if (await this.refreshChat(conversationID, signal)) this.historyOpen = false;
    },
    async refreshChat(conversationID: string, signal?: AbortSignal, failure?: AssistantChatResponse) {
      const previousGeneration = this.chatGeneration;
      const chat = await getAssistantChat(conversationID, signal);
      if (signal?.aborted || !this.isCurrentChat(previousGeneration)) {
        return false;
      }
      const generation = this.beginChatGeneration();
      const active = chat.active_request;
      // Set pending together with the messages, so the chat never shows an unanswered question while a reply is running.
      this.pending = Boolean(active);
      this.chatHistoryStale = false;
      this.conversationID = chat.id;
      this.readOnly = chat.read_only;
      this.conversationTitle = chat.title;
      this.activeRequestID = active?.request_id || "";
      this.cancellable = Boolean(active?.cancellable);
      this.activity = active?.activity ?? [];
      this.progress = active?.progress ?? "";
      this.messages = chat.messages.map((message) => ({
        role: message.role,
        text: message.content,
        context: message.context,
        activity: message.activity,
        selection: message.selection,
        sequence: message.sequence,
        artifacts: message.artifacts,
        navigation: message.navigation,
      }));
      this.unreadReplySequence = chat.unread
        ? chat.messages.filter((message) => message.role === "assistant").at(-1)?.sequence
        : undefined;
      if (failure) this.pushRequestFailure(failure);
      if (active) {
        void this.resumeAssistantMessage(chat.id, active.request_id, generation);
      }
      return true;
    },
    // Continues polling a reply that was started before the chat was opened, for example before a page reload.
    async resumeAssistantMessage(conversationID: string, requestID: string, generation: number) {
      this.pending = true;
      try {
        const response = await this.pollSelectedChat(
          { conversation_id: conversationID, request_id: requestID },
          generation,
        );
        if (this.isCurrentChat(generation)) {
          await this.finishAssistantMessage(response);
        }
      } catch (error) {
        if (this.isCurrentChat(generation)) {
          this.showRequestError(error);
        }
      } finally {
        if (this.isCurrentChat(generation)) {
          this.pending = false;
        }
      }
    },
    async pollSelectedChat(payload: AssistantChatRequest, generation: number) {
      return this.pollAssistantMessage(payload, (response) => {
        this.updateAssistantProgress(response);
        return true;
      }, () => this.isCurrentChat(generation));
    },
    // onResponse returns false once the caller has received what it needs from the request.
    async pollAssistantMessage(
      payload: AssistantChatRequest,
      onResponse: (response: AssistantChatResponse) => boolean,
      isCurrent: () => boolean = () => true,
    ): Promise<AssistantChatResponse | undefined> {
      for (let attempt = 0; attempt < 150; attempt += 1) {
        // On a new chat, wait for the saved ID and start polling for the answer separately.
        const waitTimeout = attempt === 0 && payload.message && !payload.conversation_id ? 1 : 750;
        const response = await this.requestAssistant({ ...payload, wait_timeout_ms: waitTimeout });
        if (!isCurrent()) {
          return undefined;
        }
        if (!onResponse(response) || response.status !== "in_progress") {
          return response;
        }

        payload = {
          conversation_id: response.conversation_id || payload.conversation_id,
          request_id: response.request_id || payload.request_id,
        };
        await sleep(Math.max(100, response.poll_after_ms || 1000));
        if (!isCurrent()) {
          return undefined;
        }
      }
    },
    updateAssistantProgress(response: AssistantChatResponse) {
      this.conversationID = response.conversation_id || this.conversationID;
      this.readOnly = response.read_only ?? this.readOnly;
      this.activeRequestID = response.request_id || this.activeRequestID;
      this.activity = response.activity ?? [];
      this.progress = response.progress ?? "";
      this.cancellable = Boolean(response.cancellable);
    },
    clearActivity() {
      this.activity = [];
      this.progress = "";
    },
    async stopGeneration() {
      const { chatGeneration, conversationID, activeRequestID } = this;
      if (!this.pending || !this.cancellable || this.stopping || !conversationID || !activeRequestID) return;
      this.stopping = true;
      try {
        // Keep polling. Only the worker can confirm that the chat is free again.
        await cancelAssistantChat(conversationID, activeRequestID);
      } catch (error) {
        if (!this.isCurrentChat(chatGeneration) || this.activeRequestID !== activeRequestID) return;
        if (error instanceof ApiError && error.status === 409) {
          this.cancellable = false;
        } else {
          this.pushMessage("system", t("assistant.stopFailed"));
        }
        this.stopping = false;
      }
    },
    async finishAssistantMessage(response?: AssistantChatResponse) {
      this.activeRequestID = "";
      this.stopping = false;
      this.cancellable = false;
      if (response?.status === "cancelled") {
        this.clearActivity();
        this.pushMessage("system", t("assistant.cancelled"), { activity: response.activity });
        return;
      }
      if (response?.status === "completed") {
        this.pushMessage("assistant", response.answer || t("assistant.emptyAnswer"), {
          activity: response.activity,
          sequence: response.answer_sequence,
          selection: response.selection,
          artifacts: response.artifacts,
          navigation: response.navigation,
        });
        this.unreadReplySequence = response.answer_sequence;
        this.clearActivity();
        await this.loadChats(false);
        return;
      }

      if (response?.status === "disabled") {
        this.setEnabled(false);
      }

      this.clearActivity();
      this.pushRequestFailure(response);
    },
    pushRequestFailure(response?: AssistantChatResponse) {
      const message = response
        ? response.error_message || t("assistant.status", { status: response.status })
        : t("assistant.timeout");
      this.pushMessage("system", message, { activity: response?.activity });
    },
    showRequestError(error: unknown) {
      this.chatHistoryStale = true;
      this.activeRequestID = "";
      this.clearActivity();
      const message = error instanceof Error ? error.message : t("assistant.unexpectedError");
      this.pushMessage("system", t("assistant.requestFailed", { message }));
    },
    // Return as soon as the server has accepted the first question and assigned a chat ID.
    async createChat(message: string, requestID: string, references: readonly AssistantMessageContext[] = []) {
      const context = copyContext(references);
      const response = await this.pollAssistantMessage(
        { message, request_id: requestID, ...(context && { context }) },
        (progress) => !progress.conversation_id,
      );
      if (!response) throw new Error(t("assistant.timeout"));
      return response;
    },
    openCreatedChat(message: string, response: AssistantChatResponse, references: readonly AssistantMessageContext[] = []) {
      this.newChat();
      this.pushMessage("user", message, { context: copyContext(references) });
      this.updateAssistantProgress(response);
      const generation = this.chatGeneration;
      if (response.status === "in_progress") {
        void this.resumeAssistantMessage(response.conversation_id, response.request_id, generation);
      } else {
        void this.finishAssistantMessage(response).catch((error) => {
          if (this.isCurrentChat(generation)) this.showRequestError(error);
        });
      }
    },
    async sendMessage(
      message: string, references: readonly AssistantMessageContext[] = [], title?: string,
    ): Promise<void | "invalid_request"> {
      if (this.pending) {
        return;
      }

      if (!message.trim()) {
        return;
      }

      const conversationID = this.conversationID;
      // Sending keeps the shown chat and drops any chat that is still loading.
      const generation = this.beginChatGeneration();
      const context = copyContext(references);
      const optimisticIndex = this.messages.length;
      const draft = this.prefilledPrompt;
      this.prefilledPrompt = null;
      this.pushMessage("user", message, { context });
      this.clearActivity();
      this.pending = true;

      let response: AssistantChatResponse | undefined;
      try {
        response = await this.pollSelectedChat({
          conversation_id: conversationID || undefined,
          ...(!conversationID && title && { title }),
          message,
          ...(context && { context }),
        }, generation);
        if (!this.isCurrentChat(generation)) return;
        if (conversationID && (response?.status === "failed" || response?.status === "rejected")) {
          // Another client may own the running request, or the server may have rejected our optimistic turn.
          this.chatHistoryStale = true;
          this.clearActivity();
          this.pushRequestFailure(response);
          await this.refreshChat(conversationID, undefined, response);
        } else {
          await this.finishAssistantMessage(response);
        }
      } catch (error) {
        if (this.isCurrentChat(generation)) {
          // A failed poll or history refresh must not undo an accepted question.
          if (!response && !this.activeRequestID && error instanceof ApiError && error.status === 400) {
            this.messages.splice(optimisticIndex, 1);
            this.prefilledPrompt = draft;
            this.pushMessage("system", error.message);
            return "invalid_request";
          }
          this.showRequestError(error);
        }
      } finally {
        if (this.isCurrentChat(generation)) {
          this.pending = false;
        }
      }
    },
  },
});
