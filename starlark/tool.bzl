"""lazel_tool() — wrapper over a user go_library with a generated LazelTools registry."""

load("@rules_go//go:def.bzl", "GoArchive", "GoInfo", "go_library")
load("//starlark/private:lazelgen.bzl", "lazel_gen_rule")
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
    """Declares a tool target.

    Scans the user go_library for //lazel:tool directives and generates a
    LazelTools registry in the same Go package. If no directives are present,
    a manual LazelTools function in the wrapped library is used as before.

    The target provides AgentToolInfo (name, importpath, library,
    config_defaults) and forwards rules_go providers of the wrapped library,
    so it can be passed as a Go dependency.

    Args:
        name: Bazel target name; also the configuration namespace tools.<name>.
        library: Label of a go_library (manual LazelTools or //lazel:tool funcs).
        config_defaults: Optional YAML file with tool configuration defaults.
        visibility: Standard Bazel visibility of the target.
    """
    gen_name = name + "_lazelgen"
    lazeltool_impl = name + "_lazeltool_impl"

    lazel_gen_rule(
        name = gen_name,
        library = library,
        tool_name = name,
        visibility = ["//visibility:private"],
    )

    # The wrapper shares the user package's importpath via embed and compiles
    # the generated registry together with the user's sources.
    go_library(
        name = lazeltool_impl,
        srcs = [":" + gen_name],
        embed = [library],
        deps = ["@lazel_agents//runtime/lazeltool"],
        visibility = ["//visibility:private"],
    )

    _tool_rule(
        name = name,
        library = ":" + lazeltool_impl,
        config_defaults = config_defaults,
        visibility = visibility,
    )
