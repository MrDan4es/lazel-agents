# Lazel web chat UI

Browser chat for `lazel_agent(web_ui = True)`, built with
[assistant-ui](https://www.assistant-ui.com/) (MIT, prestyled components from their shadcn registry),
Tailwind CSS v4 and React 19.

The production bundle is committed to `runtime/webui/dist` and embedded into the Go runtime with
`//go:embed`. Bazel builds therefore stay hermetic and do not need Node.js; rebuild the bundle only
when changing files in this directory:

```bash
pnpm --dir webui install
pnpm --dir webui build
```

The build writes `runtime/webui/dist` (Vite `outDir`). Commit the updated `dist` together with the
source changes.

## How it works

- `src/chatClient.ts` implements an assistant-ui `ChatModelAdapter` that POSTs to `/v1/stream`,
  parses SSE `delta` / `tool_call` / `tool_result` / `done` / `error` events and maps tool events to
  assistant-ui `tool-call` message parts (rendered as collapsible `Used tool: <name>` rows).
- `src/threadListAdapter.ts` implements `RemoteThreadListAdapter` and a per-thread
  `ThreadHistoryAdapter` on top of `/v1/sessions` (list/create/rename/archive/delete + history
  reload), so the sidebar and the selected conversation survive page reloads.
- `src/components/assistant-ui/` contains the prestyled assistant-ui components copied from the
  registry; `src/components/ui/` holds the shadcn (base-nova) primitives; `src/index.css` defines
  the dark theme tokens.
- On narrow screens the sidebar becomes an off-canvas drawer opened by the menu button in the
  thread header (backdrop/Escape closes it); on `md+` viewports it stays docked.
- Authentication is opt-in: if the API returns `401`, the UI asks for a bearer token and stores it
  in `localStorage`.
