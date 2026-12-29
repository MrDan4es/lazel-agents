"""lazel_plugin() — wrapper over a user go_library with a lazelplugin.Plugin implementation."""

load("@rules_go//go:def.bzl", "GoArchive", "GoInfo")
load("//starlark/private:providers.bzl", "AgentPluginInfo")

def _plugin_rule_impl(ctx):
    go_info = ctx.attr.library[GoInfo]
    config_defaults = None
    if ctx.attr.config_defaults:
        config_defaults = ctx.file.config_defaults
    return [
        AgentPluginInfo(
            name = ctx.attr.name,
            importpath = go_info.importpath,
            library = ctx.attr.library,
            config_defaults = config_defaults,
        ),
        # Forward rules_go providers so the generated bootstrap can import the
        # plugin package.
        go_info,
        ctx.attr.library[GoArchive],
    ]

_plugin_rule = rule(
    implementation = _plugin_rule_impl,
    attrs = {
        "library": attr.label(
            mandatory = True,
            providers = [GoInfo, GoArchive],
            doc = "User go_library exporting LazelPlugin(deps lazelplugin.Deps) (lazelplugin.Plugin, error).",
        ),
        "config_defaults": attr.label(
            allow_single_file = [".yml", ".yaml"],
            doc = "YAML with default values for plugins.<name>.",
        ),
    },
    doc = "Internal rule for lazel_plugin().",
)

def lazel_plugin(name, library, config_defaults = None, visibility = None):
    """Declares a plugin target.

    The wrapped go_library must export:

        func LazelPlugin(deps lazelplugin.Deps) (lazelplugin.Plugin, error)

    Args:
        name: Bazel target name; also the configuration namespace plugins.<name>.
        library: Label of the go_library implementing the plugin.
        config_defaults: Optional YAML file with plugin configuration defaults.
        visibility: Standard Bazel visibility of the target.
    """
    _plugin_rule(
        name = name,
        library = library,
        config_defaults = config_defaults,
        visibility = visibility,
    )
