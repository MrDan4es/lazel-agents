"""Internal rules for generating agent descriptor and bootstrap files."""

load(":providers.bzl", "AgentPluginInfo", "AgentToolInfo")

SCHEMA_VERSION = "v1"

def _go_str(s):
    return json.encode(s)

def _check_instruction(instruction, instruction_src):
    if instruction and instruction_src:
        fail("lazel_agent: only one of 'instruction' or 'instruction_src' may be set")
    if not instruction and not instruction_src:
        fail("lazel_agent: either 'instruction' (inline text) or 'instruction_src' (file) is required")

def _descriptor_impl(ctx):
    tools = []
    for tool in ctx.attr.tools:
        info = tool[AgentToolInfo]
        tools.append({
            "name": info.name,
            "importpath": info.importpath,
            "label": str(info.library.label),
        })
    plugins = []
    for plugin in ctx.attr.plugins:
        info = plugin[AgentPluginInfo]
        plugins.append({
            "name": info.name,
            "importpath": info.importpath,
            "label": str(info.library.label),
        })

    instruction = {
        "instruction": ctx.attr.instruction,
        "instruction_src": ctx.file.instruction_src.basename if ctx.file.instruction_src else "",
    }

    descriptor = {
        "schema_version": SCHEMA_VERSION,
        "name": ctx.attr.agent_name,
        "description": ctx.attr.description,
        "model": ctx.attr.model,
        "instruction": instruction["instruction"] if instruction["instruction"] else instruction["instruction_src"],
        "instruction_src": instruction["instruction_src"],
        "env_prefix": ctx.attr.env_prefix,
        "web_ui": ctx.attr.web_ui,
        "tools": tools,
        "plugins": plugins,
    }
    ctx.actions.write(
        output = ctx.outputs.descriptor,
        content = json.encode_indent(descriptor, indent = "  ") + "\n",
    )
    return [DefaultInfo(files = depset([ctx.outputs.descriptor]))]

descriptor_rule = rule(
    implementation = _descriptor_impl,
    attrs = {
        "agent_name": attr.string(mandatory = True),
        "description": attr.string(),
        "model": attr.string(mandatory = True),
        "instruction": attr.string(),
        "instruction_src": attr.label(allow_single_file = True),
        "env_prefix": attr.string(),
        "web_ui": attr.bool(default = False),
        "tools": attr.label_list(providers = [AgentToolInfo]),
        "plugins": attr.label_list(providers = [AgentPluginInfo]),
    },
    outputs = {"descriptor": "%{name}.json"},
)

def _config_defaults_gen_impl(ctx):
    args = ctx.actions.args()
    args.add("-out", ctx.outputs.out.path)
    inputs = []
    for tool in ctx.attr.tools:
        info = tool[AgentToolInfo]
        if info.config_defaults:
            inputs.append(info.config_defaults)
            args.add("-tool", "%s=%s" % (info.name, info.config_defaults.path))
    for plugin in ctx.attr.plugins:
        info = plugin[AgentPluginInfo]
        if info.config_defaults:
            inputs.append(info.config_defaults)
            args.add("-plugin", "%s=%s" % (info.name, info.config_defaults.path))
    ctx.actions.run(
        executable = ctx.executable._generator,
        arguments = [args],
        inputs = inputs,
        outputs = [ctx.outputs.out],
        tools = [ctx.executable._generator],
        mnemonic = "LazelConfigDefaultsGen",
        progress_message = "Generating tool/plugin config defaults %{label}",
    )
    return [DefaultInfo(files = depset([ctx.outputs.out]))]

config_defaults_rule = rule(
    implementation = _config_defaults_gen_impl,
    attrs = {
        "tools": attr.label_list(providers = [AgentToolInfo]),
        "plugins": attr.label_list(providers = [AgentPluginInfo]),
        "_generator": attr.label(
            default = Label("//tools/defaultsgen:defaultsgen"),
            executable = True,
            cfg = "exec",
            allow_single_file = True,
        ),
    },
    outputs = {"out": "%{name}.go"},
    doc = "Generates Go source embedding tool/plugin config_defaults YAML.",
)

def _bootstrap_impl(ctx):
    tool_imports = []
    tool_factories = []
    for tool in ctx.attr.tools:
        info = tool[AgentToolInfo]
        alias = "lazel_tool_" + info.name
        tool_imports.append("\t" + alias + " " + _go_str(info.importpath))
        tool_factories.append(
            "\t\t{Name: " + _go_str(info.name) + ", Factory: " + alias + ".LazelTools, Cleanup: " + alias + ".LazelCleanup},",
        )
    plugin_imports = []
    plugin_factories = []
    for plugin in ctx.attr.plugins:
        info = plugin[AgentPluginInfo]
        alias = "lazel_plugin_" + info.name
        plugin_imports.append("\t" + alias + " " + _go_str(info.importpath))
        plugin_factories.append(
            "\t\t{Name: " + _go_str(info.name) + ", Factory: " + alias + ".LazelPlugin},",
        )

    imports = "\n".join(tool_imports + plugin_imports)
    factories = "\n".join(tool_factories)
    plugin_factories_block = "\n".join(plugin_factories)

    # Pack all assets (instruction file when provided, config_defaults) into a
    # single //go:embed. When there are no embedded files at all, skip embed.
    embed_names = []
    if ctx.attr.instruction_src:
        embed_names.append(ctx.file.instruction_src.basename)
    if ctx.attr.config_defaults:
        embed_names.append(ctx.file.config_defaults.basename)

    embed_decl = ""
    assets_expr = "nil"
    if embed_names:
        embed_decl = "\n//go:embed " + " ".join(embed_names) + "\nvar assets embed.FS\n"
        assets_expr = "assets"
    else:
        embed_decl = "\nvar assets embed.FS\n"

    instruction_expr = _go_str(ctx.attr.instruction) if ctx.attr.instruction else _go_str(ctx.file.instruction_src.basename)
    web_ui_expr = "true" if ctx.attr.web_ui else "false"

    content = """// Code generated by lazel-agents. DO NOT EDIT.
package main

import (
\t"context"
\t"embed"
\t"fmt"
\t"os"

\t"github.com/mrdan4es/lazel-agents/runtime"
""" + imports + """
)
""" + embed_decl + """
func main() {
\tif err := runtime.Run(context.Background(), runtime.Options{
\t\tName:        """ + _go_str(ctx.attr.agent_name) + """,
\t\tDescription: """ + _go_str(ctx.attr.description) + """,
\t\tModel:       """ + _go_str(ctx.attr.model) + """,
\t\tInstruction: """ + instruction_expr + """,
\t\tEnvPrefix:   """ + _go_str(ctx.attr.env_prefix) + """,
\t\tAssets:      """ + assets_expr + """,
\t\tWebUI:       """ + web_ui_expr + """,
\t\tTools: []runtime.ToolFactory{
""" + factories + """
\t\t},
\t\tPlugins: []runtime.PluginFactory{
""" + plugin_factories_block + """
\t\t},
\t\tDefaults: lazelConfigDefaults,
\t}); err != nil {
\t\t_, _ = fmt.Fprintln(os.Stderr, err)
\t\tos.Exit(1)
\t}
}
"""
    ctx.actions.write(output = ctx.outputs.bootstrap, content = content)
    return [DefaultInfo(files = depset([ctx.outputs.bootstrap]))]

bootstrap_rule = rule(
    implementation = _bootstrap_impl,
    attrs = {
        "agent_name": attr.string(mandatory = True),
        "description": attr.string(),
        "model": attr.string(mandatory = True),
        "instruction": attr.string(),
        "instruction_src": attr.label(allow_single_file = True),
        "env_prefix": attr.string(),
        "web_ui": attr.bool(default = False),
        "config_defaults": attr.label(allow_single_file = [".yml", ".yaml"]),
        "tools": attr.label_list(providers = [AgentToolInfo]),
        "plugins": attr.label_list(providers = [AgentPluginInfo]),
    },
    outputs = {"bootstrap": "%{name}.go"},
)
