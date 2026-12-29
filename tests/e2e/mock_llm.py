#!/usr/bin/env python3
"""Minimal OpenAI Chat Completions compatible mock LLM for lazel-agents e2e.

Behavior:
- First request with no tool messages: responds with a tool call
  todo_add(title="buy milk").
- After a tool response: responds with a final assistant message.
- Supports stream=true (SSE chat.completion.chunk) for POST /v1/stream.
"""
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


def build_response(body):
    messages = body.get("messages", [])
    has_tool = any(m.get("role") == "tool" for m in messages)
    if not has_tool:
        message = {
            "role": "assistant",
            "content": None,
            "tool_calls": [{
                "id": "call_1",
                "type": "function",
                "function": {
                    "name": "todo_add",
                    "arguments": json.dumps({"title": "buy milk"}),
                },
            }],
        }
        finish = "tool_calls"
    else:
        tool_content = next(
            (m.get("content", "") for m in messages if m.get("role") == "tool"),
            "",
        )
        message = {
            "role": "assistant",
            "content": "Task added: " + str(tool_content),
        }
        finish = "stop"
    return message, finish


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        pass

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        body = json.loads(self.rfile.read(length) or b"{}")
        model = body.get("model", "mock")
        stream = body.get("stream", False)
        message, finish = build_response(body)

        if not stream:
            resp = {
                "id": "chatcmpl-mock",
                "object": "chat.completion",
                "created": 0,
                "model": model,
                "choices": [{"index": 0, "message": message, "finish_reason": finish}],
                "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
            }
            data = json.dumps(resp).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        def send(chunk):
            self.wfile.write(("data: " + json.dumps(chunk) + "\n\n").encode())
            self.wfile.flush()

        base = {"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0, "model": model}
        if message.get("tool_calls"):
            delta = {"role": "assistant", "tool_calls": [{
                "index": 0, "id": "call_1", "type": "function",
                "function": {"name": "todo_add", "arguments": json.dumps({"title": "buy milk"})},
            }]}
            send({**base, "choices": [{"index": 0, "delta": delta, "finish_reason": None}]})
        else:
            text = message.get("content", "")
            steps = [text[i:i + 4] for i in range(0, len(text), 4)]
            for i, part in enumerate(steps):
                send({**base, "choices": [{"index": 0, "delta": {"content": part}, "finish_reason": None}]})
                time.sleep(0.01)
        send({**base, "choices": [{"index": 0, "delta": {}, "finish_reason": finish}]})
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 18081
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
