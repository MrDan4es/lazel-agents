"""Public Starlark API for lazel-agents (re-export)."""

load("//starlark:agent.bzl", _lazel_agent = "lazel_agent")
load("//starlark:plugin.bzl", _lazel_plugin = "lazel_plugin")
load("//starlark:tool.bzl", _lazel_tool = "lazeltool")

lazel_agent = _lazel_agent
lazel_plugin = _lazel_plugin
lazel_tool = _lazel_tool
