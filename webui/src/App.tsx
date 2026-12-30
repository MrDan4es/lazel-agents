import { useCallback, useEffect, useMemo, useState } from "react";
import {
  AssistantRuntimeProvider,
  useAui,
  useAuiState,
  useLocalRuntime,
  useRemoteThreadListRuntime,
} from "@assistant-ui/react";
import { MenuIcon, XIcon } from "lucide-react";
import { createChatClient } from "./chatClient";
import { authHeaders, getStoredToken, setStoredToken } from "./api";
import { threadListAdapter } from "./threadListAdapter";
import { ThreadRoot } from "@/components/assistant-ui/elements/thread.aui";
import {
  ThreadListItems,
  ThreadListNew,
  ThreadListRoot,
} from "@/components/assistant-ui/elements/thread-list.aui";

type Metadata = {
  name?: string;
  description?: string;
  model?: string;
};

function useThreadRuntime() {
  const aui = useAui();

  const adapter = useMemo(
    () =>
      createChatClient({
        async ensureSessionID() {
          const state = aui.threadListItem.getState();
          if (state.remoteId) {
            return state.remoteId;
          }
          const { remoteId } = await aui.threadListItem.initialize();
          return remoteId;
        },
      }).adapter,
    [aui],
  );

  return useLocalRuntime(adapter);
}

function NewChatButton({ onNavigate }: { onNavigate?: () => void }) {
  return (
    <ThreadListNew
      className="h-8 w-full justify-start gap-1.5 px-2.5 text-sm font-normal"
      onClick={onNavigate}
    />
  );
}

function Sidebar({
  meta,
  needsAuth,
  onAuthNeeded,
  open,
  onClose,
}: {
  meta: Metadata;
  needsAuth: boolean;
  onAuthNeeded: () => void;
  open: boolean;
  onClose: () => void;
}) {
  const [error, setError] = useState<string | null>(null);
  const loadError = useAuiState((s) => s.threads.loadError);
  const isLoading = useAuiState((s) => s.threads.isLoading);

  useEffect(() => {
    if (loadError) {
      setError(loadError instanceof Error ? loadError.message : String(loadError));
    } else {
      setError(null);
    }
  }, [loadError]);

  useEffect(() => {
    const handler = () => onAuthNeeded();
    window.addEventListener("lazel-unauthorized", handler);
    return () => window.removeEventListener("lazel-unauthorized", handler);
  }, [onAuthNeeded]);

  useEffect(() => {
    if (!open) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, onClose]);

  return (
    <>
      {open && (
        <div
          className="fixed inset-0 z-30 bg-black/60 md:hidden"
          aria-hidden="true"
          onClick={onClose}
        />
      )}
      <aside
        className={`fixed inset-y-0 start-0 z-40 flex h-dvh w-[260px] max-w-[85vw] shrink-0 flex-col border-e border-border/70 bg-[#0b0d12] transition-transform duration-200 md:static md:z-auto md:w-[260px] md:max-w-none md:translate-x-0 ${
          open ? "translate-x-0" : "-translate-x-full rtl:translate-x-full"
        }`}
      >
        <div className="flex items-center justify-between gap-3 px-3 py-3">
          <div className="flex min-w-0 items-center gap-2">
            <div className="grid size-7 shrink-0 place-items-center rounded-md bg-primary text-xs font-bold text-primary-foreground">
              L
            </div>
            <div className="min-w-0">
              <div className="truncate text-sm font-medium">{meta.name || "Lazel Agent"}</div>
              <div className="truncate text-[11px] text-muted-foreground">
                {meta.model || "browser chat"}
              </div>
            </div>
          </div>
          <button
            type="button"
            className="text-muted-foreground hover:text-foreground grid size-7 shrink-0 place-items-center rounded-md md:hidden"
            aria-label="Close sidebar"
            onClick={onClose}
          >
            <XIcon className="size-4" />
          </button>
        </div>

        <div className="px-2">
          <NewChatButton onNavigate={onClose} />
        </div>

        <div className="flex-1 overflow-y-auto px-2 py-3" onClick={onClose}>
          {isLoading && (
            <div className="px-2 text-xs text-muted-foreground">Loading sessions…</div>
          )}
          {error && !isLoading && !needsAuth && (
            <div className="rounded-md border border-destructive/40 bg-destructive/10 px-2 py-1.5 text-xs text-destructive">
              {error}
            </div>
          )}
          {needsAuth && !isLoading && (
            <div className="px-2 text-xs text-muted-foreground">
              Enter a token to load sessions.
            </div>
          )}
          {!isLoading && !error && !needsAuth && (
            <ThreadListRoot>
              <ThreadListItems />
            </ThreadListRoot>
          )}
        </div>
      </aside>
    </>
  );
}

export function App() {
  const [meta, setMeta] = useState<Metadata>({});
  const [needsAuth, setNeedsAuth] = useState(false);
  const [tokenDraft, setTokenDraft] = useState(() => getStoredToken());
  const [runtimeKey, setRuntimeKey] = useState(0);

  const markAuthNeeded = useCallback(() => setNeedsAuth(true), []);

  const loadMetadata = useCallback(async () => {
    try {
      const response = await fetch("/metadata", { headers: authHeaders() });
      if (response.status === 401 || response.status === 403) {
        setNeedsAuth(true);
        return;
      }
      if (!response.ok) {
        return;
      }
      setNeedsAuth(false);
      setMeta((await response.json()) as Metadata);
    } catch {
      // The chat still works if metadata is unavailable; errors surface on send.
    }
  }, []);

  useEffect(() => {
    void loadMetadata();
  }, [loadMetadata]);

  const saveToken = useCallback(() => {
    setStoredToken(tokenDraft.trim());
    setRuntimeKey((value) => value + 1);
    void loadMetadata();
  }, [tokenDraft, loadMetadata]);

  return (
    <AssistantChat
      key={runtimeKey}
      meta={meta}
      needsAuth={needsAuth}
      tokenDraft={tokenDraft}
      onTokenDraftChange={setTokenDraft}
      onSaveToken={saveToken}
      onAuthNeeded={markAuthNeeded}
    />
  );
}

function AssistantChat({
  meta,
  needsAuth,
  tokenDraft,
  onTokenDraftChange,
  onSaveToken,
  onAuthNeeded,
}: {
  meta: Metadata;
  needsAuth: boolean;
  tokenDraft: string;
  onTokenDraftChange: (value: string) => void;
  onSaveToken: () => void;
  onAuthNeeded: () => void;
}) {
  const [sidebarOpen, setSidebarOpen] = useState(false);

  const runtime = useRemoteThreadListRuntime({
    runtimeHook: useThreadRuntime,
    adapter: threadListAdapter,
  });

  const closeSidebar = useCallback(() => setSidebarOpen(false), []);
  const openSidebar = useCallback(() => setSidebarOpen(true), []);

  return (
    <AssistantRuntimeProvider runtime={runtime}>
      <div className="relative flex h-dvh w-full overflow-hidden bg-[#0b0d12] text-foreground dark">
        <Sidebar
          meta={meta}
          needsAuth={needsAuth}
          onAuthNeeded={onAuthNeeded}
          open={sidebarOpen}
          onClose={closeSidebar}
        />
        <main className="flex min-w-0 flex-1 flex-col">
          {needsAuth && (
            <div className="flex flex-wrap items-center gap-2 border-b border-border/70 bg-card px-4 py-2 text-sm">
              <span>API authentication is enabled.</span>
              <input
                type="password"
                className="min-w-[160px] flex-1 rounded-md border border-border bg-input/30 px-2 py-1 text-sm outline-none focus-visible:border-ring"
                placeholder="Bearer token"
                value={tokenDraft}
                onChange={(event) => onTokenDraftChange(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter") {
                    onSaveToken();
                  }
                }}
              />
              <button
                type="button"
                className="rounded-md bg-primary px-3 py-1 text-sm text-primary-foreground"
                onClick={onSaveToken}
              >
                Apply
              </button>
            </div>
          )}
          <div className="min-h-0 flex-1">
            <ThreadRoot
              isEmpty={false}
              autoFocus
              showHeader
              headerLeading={
                <button
                  type="button"
                  className="text-muted-foreground hover:text-foreground -ms-2 grid size-8 shrink-0 place-items-center rounded-md md:hidden"
                  aria-label="Open sidebar"
                  onClick={openSidebar}
                >
                  <MenuIcon className="size-5" />
                </button>
              }
            />
          </div>
        </main>
      </div>
    </AssistantRuntimeProvider>
  );
}
