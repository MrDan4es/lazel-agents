const TOKEN_KEY = "lazel_webui_token";

export function getStoredToken(): string {
  try {
    return window.localStorage.getItem(TOKEN_KEY) ?? "";
  } catch {
    return "";
  }
}

export function setStoredToken(token: string): void {
  try {
    if (token) {
      window.localStorage.setItem(TOKEN_KEY, token);
    } else {
      window.localStorage.removeItem(TOKEN_KEY);
    }
  } catch {
    // localStorage may be unavailable (private mode); ignore.
  }
}

export function authHeaders(): Record<string, string> {
  const token = getStoredToken().trim();
  return token ? { Authorization: `Bearer ${token}` } : {};
}

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

export function notifyUnauthorized(): void {
  window.dispatchEvent(new Event("lazel-unauthorized"));
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = { ...authHeaders() };
  if (init?.body && !(init.body instanceof FormData)) {
    headers["Content-Type"] = "application/json";
  }
  if (init?.headers) {
    Object.assign(headers, init.headers as Record<string, string>);
  }

  const response = await fetch(path, { ...init, headers });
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
    throw new ApiError(response.status, message);
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

export type SessionStatus = "regular" | "archived";

export type SessionSummary = {
  id: string;
  title?: string;
  status: SessionStatus;
  updated_at: string;
};

export type SessionPart =
  | { type: "text"; text: string }
  | {
      type: "tool-call";
      tool_call_id: string;
      tool_name: string;
      args?: Record<string, unknown>;
      result?: unknown;
      is_error?: boolean;
    };

export type SessionMessage = {
  id: string;
  role: "user" | "assistant";
  parts: SessionPart[];
  created_at?: string;
};

export type SessionDetail = SessionSummary & {
  messages: SessionMessage[];
};
