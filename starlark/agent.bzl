"""lazel_agent() — declarative description of an AI agent."""

load("@rules_go//go:def.bzl", "go_binary", "go_library")
load("//starlark/private:descriptor.bzl", "bootstrap_rule", "config_defaults_rule", "descriptor_rule")
load("//starlark/private:image.bzl", "lazel_image")

def _normalize_env_prefix(name, env_prefix):
    """Validates and normalizes an env prefix to UPPER_SNAKE_CASE.

    Allowed input characters: [A-Za-z0-9_]. Empty value means the default
    "LAZEL" is used by the runtime.
    """
    if not env_prefix:
        return "LAZEL"
    for ch in env_prefix.elems():
        if ch not in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_":
            fail(name + ": env_prefix %r must match [a-z][a-z0-9_]*" % env_prefix)
    if not env_prefix[0].isalpha():
        fail(name + ": env_prefix %r must start with a letter" % env_prefix)
    return env_prefix.upper()

def _validate_instruction(name, instruction, instruction_src):
    if instruction and instruction_src:
        fail(name + ": only one of 'instruction' or 'instruction_src' may be set")
    if not instruction and not instruction_src:
        fail(name + ": either 'instruction' (inline text) or 'instruction_src' (file label) is required")

def lazel_agent(
        name,
        description = "",
        model = None,
        instruction = "",
        instruction_src = None,
        tools = None,
        plugins = None,
        config_defaults = None,
        env_prefix = None,
        web_ui = False,
        visibility = None):
    """Declares an agent: descriptor, bootstrap, binary and OCI image targets.

    Args:
        name: Agent name and base name of all generated targets.
        description: Human-readable description.
        model: Default model in <provider>/<model> format (MVP: openai/<model>).
        instruction: System prompt text (inline). Exactly one of instruction or
            instruction_src must be set.
        instruction_src: Label of a system prompt file. Exactly one of
            instruction or instruction_src must be set.
        tools: List of lazeltool() targets.
        plugins: List of lazel_plugin() targets.
        config_defaults: Optional YAML with non-secret runtime defaults.
        env_prefix: Optional environment variable prefix override, e.g.
            "todo_agent" -> "TODO_AGENT_*". Defaults to "LAZEL".
        web_ui: When True, embed the browser chat UI and serve it on GET /.
            Disabled by default.
        visibility: Visibility of the main agent targets.
    """
    if not model:
        fail("lazel_agent: model is required")
    _validate_instruction(name, instruction, instruction_src)
    env_prefix = _normalize_env_prefix(name, env_prefix)

    tools = tools or []
    plugins = plugins or []
    visibility = visibility or ["//visibility:public"]

    # Descriptor target: :<name>_descriptor
    descriptor_rule(
        name = name + "_descriptor",
        agent_name = name,
        description = description,
        model = model,
        instruction = instruction,
        instruction_src = instruction_src,
        env_prefix = env_prefix,
        web_ui = web_ui,
        tools = tools,
        plugins = plugins,
        visibility = visibility,
    )

    # Bootstrap: generated main.go.
    bootstrap_rule(
        name = name + "_bootstrap_gen",
        agent_name = name,
        description = description,
        model = model,
        instruction = instruction,
        instruction_src = instruction_src,
        env_prefix = env_prefix,
        web_ui = web_ui,
        tools = tools,
        plugins = plugins,
        config_defaults = config_defaults,
        visibility = ["//visibility:private"],
    )

    # Files embedded into the binary: instruction file (if any) and config
    # defaults (if any).
    embedsrcs = []
    if instruction_src:
        embedsrcs.append(instruction_src)
    if config_defaults:
        embedsrcs.append(config_defaults)

    # Embedded config_defaults YAML snippets for tools/plugins.
    config_defaults_rule(
        name = name + "_config_defaults_gen",
        tools = tools,
        plugins = plugins,
        visibility = ["//visibility:private"],
    )

    # Generated main package. lazeltool() targets forward GoInfo, so they are
    # valid Go dependencies and the bootstrap can import the user libraries.
    go_library(
        name = name + "_bootstrap_lib",
        srcs = [
            ":" + name + "_bootstrap_gen",
            ":" + name + "_config_defaults_gen",
        ],
        importpath = "github.com/mrdan4es/lazel-agents/bootstrap/" + name,
        visibility = ["//visibility:private"],
        deps = ["@lazel_agents//runtime:runtime"] + tools + plugins,
        embedsrcs = embedsrcs,
    )

    # Executable agent binary: :<name>
    go_binary(
        name = name,
        embed = [":" + name + "_bootstrap_lib"],
        visibility = visibility,
    )

    # OCI image, tarball and secret-validated metadata: :<name>_image,
    # :<name>_image_tarball, :<name>_image_load.
    lazel_image(
        name = name,
        binary = ":" + name,
        agent_name = name,
        description = description,
        model = model,
        env_prefix = env_prefix,
        config_defaults = config_defaults,
        descriptor = ":" + name + "_descriptor",
        tools = tools,
        plugins = plugins,
        visibility = visibility,
    )
