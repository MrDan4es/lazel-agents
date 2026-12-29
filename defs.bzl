"""Public Starlark API for lazel-agents (re-export)."""

load("//starlark:agent.bzl", _lazel_agent = "lazel_agent")
load("//starlark:tool.bzl", _lazel_tool = "lazeltool")

lazel_agent = _lazel_agent
lazel_tool = _lazel_tool
