import { withWebBasePath } from "../runtimeConfig";
import { apiRequest } from "./client";
import type {
  AssistantArtifactsResponse,
  AssistantChatHistory,
  AssistantChatRequest,
  AssistantChatResponse,
  AssistantChatTitleResponse,
  AssistantChatsResponse,
  AssistantPostmortem,
  AssistantSuggestionsResponse,
  AssistantUsageQuery,
  AssistantUsageResponse,
} from "./types";

export function listAssistantArtifacts(
  query: { cursor?: string; limit?: number } = {},
  signal?: AbortSignal,
): Promise<AssistantArtifactsResponse> {
  const params = new URLSearchParams();
  if (query.cursor) params.set("cursor", query.cursor);
  if (query.limit !== undefined) params.set("limit", String(query.limit));
  const suffix = params.size > 0 ? `?${params}` : "";
  return apiRequest<AssistantArtifactsResponse>(`/api/v1/assistant/artifacts${suffix}`, { signal });
}

export function generateAssistantPostmortem(conversationID: string): Promise<AssistantPostmortem> {
  return apiRequest<AssistantPostmortem>(
    `/api/v1/assistant/chats/${encodeURIComponent(conversationID)}/postmortem`,
    { method: "POST" },
  );
}

export function getAssistantPostmortem(postmortemID: string, signal?: AbortSignal): Promise<AssistantPostmortem> {
  return apiRequest<AssistantPostmortem>(
    `/api/v1/assistant/postmortems/${encodeURIComponent(postmortemID)}`,
    { signal },
  );
}

export function getAssistantSuggestions(): Promise<AssistantSuggestionsResponse> {
  return apiRequest<AssistantSuggestionsResponse>("/api/assistant/suggestions");
}

export function sendAssistantChat(payload: AssistantChatRequest): Promise<AssistantChatResponse> {
  return apiRequest<AssistantChatResponse>("/api/v1/assistant/chat", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
    },
    body: JSON.stringify(payload),
  });
}

export function listAssistantChats(): Promise<AssistantChatsResponse> {
  return apiRequest<AssistantChatsResponse>("/api/v1/assistant/chats");
}

export function assistantChatMarkdownURL(conversationID: string): string {
  return withWebBasePath(`/api/v1/assistant/chats/${encodeURIComponent(conversationID)}/export.md`);
}

export function getAssistantChat(conversationID: string, signal?: AbortSignal): Promise<AssistantChatHistory> {
  return apiRequest<AssistantChatHistory>(`/api/v1/assistant/chats/${encodeURIComponent(conversationID)}`, { signal });
}

export function cancelAssistantChat(conversationID: string, requestID: string): Promise<void> {
  return apiRequest<void>(`/api/v1/assistant/chats/${encodeURIComponent(conversationID)}/cancel`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ request_id: requestID }),
  });
}

export function markAssistantChatRead(conversationID: string, sequence: number): Promise<void> {
  return apiRequest<void>(`/api/v1/assistant/chats/${encodeURIComponent(conversationID)}/read`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ sequence }),
  });
}

export function renameAssistantChat(conversationID: string, title: string): Promise<AssistantChatTitleResponse> {
  return apiRequest<AssistantChatTitleResponse>(
    `/api/v1/assistant/chats/${encodeURIComponent(conversationID)}/title`,
    {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ title }),
    },
  );
}

export function getAssistantUsage(
  query: AssistantUsageQuery,
  signal?: AbortSignal,
): Promise<AssistantUsageResponse> {
  const params = new URLSearchParams({ from: query.from, to: query.to, interval: query.interval });
  return apiRequest<AssistantUsageResponse>(`/api/v1/assistant/usage?${params}`, { signal });
}
