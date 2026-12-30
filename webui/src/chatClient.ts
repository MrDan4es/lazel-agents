import type {
  ChatModelAdapter,
  ThreadAssistantMessagePart,
  ThreadMessage,
} from "@assistant-ui/react";
import { authHeaders, notifyUnauthorized } from "./api";

type ToolCallPart = Extract<ThreadAssistantMessagePart, { type: "tool-call" }>;

export type ChatClientOptions = {
  /** Ensures the current backend session exists and returns its id. */
  ensureSessionID: () => Promise<string>;
};

export type ChatClient = {
  adapter: ChatModelAdapter;
};

function lastUserText(messages: readonly ThreadMessage[]): string {
  for (let i = messages.length - 1; i >= 0; i--) {
    const message = messages[i];
    if (message.role !== "user") {
      continue;
    }
    return message.content
      .filter((part): part is { type: "text"; text: string } => part.type === "text")
      .map((part) => part.text)
      .join("\n")
      .trim();
  }
  return "";
}

type SSEEvent = {
  event: string;
  data: Record<string, unknown>;
};

function parseSSEBlock(block: string): SSEEvent | null {
  let event = "message";
  const dataLines: string[] = [];
  for (const line of block.split(/\r?\n/)) {
    if (line.startsWith("event:")) {
      event = line.slice("event:".length).trim();
    } else if (line.startsWith("data:")) {
      dataLines.push(line.slice("data:".length).trimStart());
    }
  }
  if (dataLines.length === 0) {
    return null;
  }
  try {
    const parsed = JSON.parse(dataLines.join("\n")) as unknown;
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
      return { event, data: parsed as Record<string, unknown> };
    }
  } catch {
    // Ignore malformed frames; a later frame may still be valid.
  }
  return null;
}

function asRecord(value: unknown): Record<string, unknown> {
  if (value && typeof value === "object" && !Array.isArray(value)) {
    return value as Record<string, unknown>;
  }
  return {};
}

function appendText(content: ThreadAssistantMessagePart[], delta: string): void {
  if (!delta) {
    return;
  }
  const last = content[content.length - 1];
  if (last && last.type === "text") {
    content[content.length - 1] = { ...last, text: last.text + delta };
  } else {
    content.push({ type: "text", text: delta });
  }
}

function applyToolCall(content: ThreadAssistantMessagePart[], data: Record<string, unknown>): void {
  const toolCallId = typeof data.tool_call_id === "string" ? data.tool_call_id : "";
  const name = typeof data.name === "string" ? data.name : "";
  if (!toolCallId || !name) {
    return;
  }
  const args = asRecord(data.args);
  const existing = content.findIndex(
    (part) => part.type === "tool-call" && part.toolCallId === toolCallId,
  );
  if (existing !== -1) {
    return;
  }
  const part: ToolCallPart = {
    type: "tool-call",
    toolCallId,
    toolName: name,
    argsText: JSON.stringify(args),
    args: args as ToolCallPart["args"],
  };
  content.push(part);
}

function applyToolResult(
  content: ThreadAssistantMessagePart[],
  data: Record<string, unknown>,
): void {
  const toolCallId = typeof data.tool_call_id === "string" ? data.tool_call_id : "";
  if (!toolCallId) {
    return;
  }
  const result = data.result === undefined ? null : data.result;
  const isError = data.is_error === true;
  const index = content.findIndex(
    (part) => part.type === "tool-call" && part.toolCallId === toolCallId,
  );
  if (index === -1) {
    const name = typeof data.name === "string" ? data.name : "";
    if (!name) {
      return;
    }
    const part: ToolCallPart = {
      type: "tool-call",
      toolCallId,
      toolName: name,
      args: {} as ToolCallPart["args"],
      argsText: "{}",
      result,
      isError,
    };
    content.push(part);
    return;
  }
  const part = content[index] as ToolCallPart;
  content[index] = { ...part, result, isError };
}

/**
 * Creates an assistant-ui ChatModelAdapter backed by the Lazel
 * POST /v1/stream SSE endpoint. Tool calls/results are mapped to
 * assistant-ui tool-call message parts.
 */
export function createChatClient(options: ChatClientOptions): ChatClient {
  const adapter: ChatModelAdapter = {
    async *run({ messages, abortSignal }) {
      const input = lastUserText(messages);
      if (!input) {
        yield { content: [{ type: "text", text: "Please enter a message." }] };
        return;
      }

      const sessionID = await options.ensureSessionID();
      const response = await fetch("/v1/stream", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Accept: "text/event-stream",
          ...authHeaders(),
        },
        body: JSON.stringify({ input, session_id: sessionID }),
        signal: abortSignal,
      });

      if (!response.ok) {
        let message = `Request failed (${response.status})`;
        try {
          const body = (await response.json()) as { error?: string };
          if (body.error) {
            message = body.error;
          }
        } catch {
          // Non-JSON error body; keep the status-based message.
        }
        if (response.status === 401) {
          notifyUnauthorized();
          message = "Authentication required. Enter a bearer token to continue.";
        }
        throw new Error(message);
      }
      if (!response.body) {
        throw new Error("Streaming response body is unavailable");
      }

      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      let content: ThreadAssistantMessagePart[] = [];
      let finished = false;

      const handleEvent = (event: SSEEvent): ThreadAssistantMessagePart[] | null => {
        switch (event.event) {
          case "delta": {
            const delta = typeof event.data.delta === "string" ? event.data.delta : "";
            const before = content.length;
            appendText(content, delta);
            return content.length !== before || delta ? [...content] : null;
          }
          case "tool_call":
            applyToolCall(content, event.data);
            return [...content];
          case "tool_result":
            applyToolResult(content, event.data);
            return [...content];
          case "done":
            finished = true;
            return null;
          case "error": {
            const message =
              typeof event.data.error === "string" ? event.data.error : "Agent run failed";
            throw new Error(message);
          }
          default:
            return null;
        }
      };

      try {
        while (!finished) {
          const { value, done } = await reader.read();
          if (done) {
            buffer += decoder.decode();
            break;
          }
          buffer += decoder.decode(value, { stream: true });

          let boundary = buffer.indexOf("\n\n");
          while (boundary !== -1) {
            const rawBlock = buffer.slice(0, boundary);
            buffer = buffer.slice(boundary + 2);
            boundary = buffer.indexOf("\n\n");

            const event = parseSSEBlock(rawBlock);
            if (!event) {
              continue;
            }
            const update = handleEvent(event);
            if (update) {
              yield { content: update };
            }
            if (finished) {
              break;
            }
          }
        }

        // Flush a trailing frame without the final blank line.
        if (!finished && buffer.trim()) {
          const event = parseSSEBlock(buffer.trim());
          if (event) {
            const update = handleEvent(event);
            if (update) {
              yield { content: update };
            }
          }
        }
      } finally {
        reader.releaseLock();
      }
    },
  };

  return { adapter };
}
