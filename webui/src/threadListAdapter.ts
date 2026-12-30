import { useMemo } from "react";
import { createAssistantStream } from "assistant-stream";
import {
  ExportedMessageRepository,
  useAui,
  type RemoteThreadListAdapter,
  type ThreadHistoryAdapter,
  type ThreadMessage,
  type ThreadMessageLike,
} from "@assistant-ui/react";
import {
  api,
  type SessionDetail,
  type SessionMessage,
  type SessionStatus,
  type SessionSummary,
} from "./api";

/** Archived flag per session id, tracked for this browser session. */
const archivedOverrides = new Map<string, SessionStatus>();

type ThreadMessageLikePart = Exclude<ThreadMessageLike["content"], string>[number];

function toMetadata(session: SessionSummary) {
  const updatedAt = session.updated_at ? new Date(session.updated_at) : undefined;
  return {
    remoteId: session.id,
    status: archivedOverrides.get(session.id) ?? session.status,
    title: session.title || undefined,
    lastMessageAt: updatedAt && !Number.isNaN(updatedAt.getTime()) ? updatedAt : undefined,
  };
}

function toThreadMessageLike(message: SessionMessage): ThreadMessageLike {
  const createdAt = message.created_at ? new Date(message.created_at) : undefined;
  if (message.role === "user") {
    const text = message.parts
      .filter((part): part is { type: "text"; text: string } => part.type === "text")
      .map((part) => part.text)
      .join("");
    return {
      id: message.id,
      role: "user",
      content: text,
      createdAt,
    };
  }

  const content: ThreadMessageLikePart[] = message.parts.map((part): ThreadMessageLikePart => {
    if (part.type === "text") {
      return { type: "text", text: part.text };
    }
    const args = part.args ?? {};
    const toolCall = {
      type: "tool-call",
      toolCallId: part.tool_call_id,
      toolName: part.tool_name,
      args: args as Extract<ThreadMessageLikePart, { type: "tool-call" }>["args"],
      argsText: JSON.stringify(args),
      result: part.result,
      isError: part.is_error === true,
    } satisfies ThreadMessageLikePart;
    return toolCall;
  });

  return {
    id: message.id,
    role: "assistant",
    content,
    createdAt,
    status: { type: "complete", reason: "stop" },
  };
}

function firstUserText(messages: readonly ThreadMessage[]): string {
  for (const message of messages) {
    if (message.role !== "user") {
      continue;
    }
    for (const part of message.content) {
      if (part.type === "text" && part.text.trim()) {
        const firstLine = part.text.trim().split("\n")[0]?.trim() ?? "";
        return Array.from(firstLine).slice(0, 60).join("");
      }
    }
  }
  return "New chat";
}

function useThreadAdapters() {
  const aui = useAui();
  return useMemo(() => {
    const history: ThreadHistoryAdapter = {
      async load() {
        const remoteId = aui.threadListItem.getState().remoteId;
        if (!remoteId) {
          return { messages: [] };
        }
        const detail = await api<SessionDetail>(
          `/v1/sessions/${encodeURIComponent(remoteId)}`,
        );
        return ExportedMessageRepository.fromArray(detail.messages.map(toThreadMessageLike));
      },
      // ADK persists turns in its session service while the run streams; the
      // frontend only reads history back on reload/switch.
      async append() {},
      async update() {},
      async delete() {},
    };
    return { history };
  }, [aui]);
}

export const threadListAdapter: RemoteThreadListAdapter = {
  storeKey: "lazel-sessions-v1",
  unstable_useAdapters: useThreadAdapters,

  async list() {
    const response = await api<{ sessions: SessionSummary[] }>("/v1/sessions");
    return { threads: (response.sessions ?? []).map(toMetadata) };
  },

  async initialize() {
    const created = await api<SessionSummary>("/v1/sessions", {
      method: "POST",
      body: "{}",
    });
    return { remoteId: created.id };
  },

  async fetch(remoteId) {
    const detail = await api<SessionDetail>(`/v1/sessions/${encodeURIComponent(remoteId)}`);
    return toMetadata(detail);
  },

  async rename(remoteId, newTitle) {
    await api(`/v1/sessions/${encodeURIComponent(remoteId)}`, {
      method: "PATCH",
      body: JSON.stringify({ title: newTitle }),
    });
  },

  async archive(remoteId) {
    archivedOverrides.set(remoteId, "archived");
    await api(`/v1/sessions/${encodeURIComponent(remoteId)}`, {
      method: "PATCH",
      body: JSON.stringify({ archived: true }),
    });
  },

  async unarchive(remoteId) {
    archivedOverrides.set(remoteId, "regular");
    await api(`/v1/sessions/${encodeURIComponent(remoteId)}`, {
      method: "PATCH",
      body: JSON.stringify({ archived: false }),
    });
  },

  async delete(remoteId) {
    archivedOverrides.delete(remoteId);
    await api(`/v1/sessions/${encodeURIComponent(remoteId)}`, {
      method: "DELETE",
    });
  },

  async generateTitle(remoteId, messages) {
    const title = firstUserText(messages);
    await api(`/v1/sessions/${encodeURIComponent(remoteId)}`, {
      method: "PATCH",
      body: JSON.stringify({ title }),
    });
    return createAssistantStream((controller) => {
      controller.appendText(title);
    });
  },
};
