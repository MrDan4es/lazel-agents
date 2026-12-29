"""lazel_tool() — thin wrapper over a user go_library exporting LazelTools."""

load("@rules_go//go:def.bzl", "GoArchive", "GoInfo")
load("//starlark/private:providers.bzl", "AgentToolInfo")

def _tool_rule_impl(ctx):
    go_info = ctx.attr.library[GoInfo]
    config_defaults = None
    if ctx.attr.config_defaults:
        config_defaults = ctx.attr.config_defaults

    return [
        AgentToolInfo(
            name = ctx.attr.name,
            importpath = go_info.importpath,
            library = ctx.attr.library,
            config_defaults = config_defaults,
        ),
        # Forward rules_go providers; GoArchive references the compiled archive
        # in the current configuration, so this works in deps of go_library.
        go_info,
        ctx.attr.library[GoArchive],
    ]

_tool_rule = rule(
    implementation = _tool_rule_impl,
    attrs = {
        "library": attr.label(
            mandatory = True,
            providers = [GoInfo, GoArchive],
            doc = "User go_library that exports LazelTools(deps lazeltool.Deps).",
        ),
        "config_defaults": attr.label(
            allow_single_file = [".yml", ".yaml"],
            doc = "YAML with default values for tools.<name>.",
        ),
    },
    doc = "Internal rule for lazeltool().",
)

def lazeltool(name, library, config_defaults = None, visibility = None):
    """Declares a tool target (thin wrapper over a go_library).

    The target provides AgentToolInfo (name, importpath, library,
    config_defaults) and forwards rules_go providers of the wrapped library,
    so it can be passed as a Go dependency.

    Args:
        name: Bazel target name; also the configuration namespace tools.<name>.
        library: Label of a go_library exporting LazelTools.
        config_defaults: Optional YAML file with tool configuration defaults.
        visibility: Standard Bazel visibility of the target.
    """
    _tool_rule(
        name = name,
        library = library,
        config_defaults = config_defaults,
        visibility = visibility,
    )
