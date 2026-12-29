"""Providers for lazel-agents rules."""

AgentToolInfo = provider(
    doc = "Declarative information about a lazeltool() target.",
    fields = {
        "name": "Tool namespace (configuration prefix tools.<name>).",
        "importpath": "Go import path of the user go_library.",
        "library": "Label of the user go_library.",
        "config_defaults": "Optional File of the tool config_defaults YAML.",
    },
)

AgentPluginInfo = provider(
    doc = "Declarative information about a lazel_plugin() target.",
    fields = {
        "name": "Plugin namespace (configuration prefix plugins.<name>).",
        "importpath": "Go import path of the user go_library.",
        "library": "Label of the user go_library.",
        "config_defaults": "Optional File of the plugin config_defaults YAML.",
    },
)

AgentInfo = provider(
    doc = "Declarative information about a lazeltool() target.",
    fields = {
        "name": "Agent name.",
        "description": "Human-readable description.",
        "model": "Default model in <provider>/<model> format.",
        "instruction": "Label of the system prompt file.",
        "tools": "List of AgentToolInfo.",
        "config_defaults": "Optional Label of the agent config_defaults YAML.",
        "visibility": "Visibility of the generated targets.",
    },
)
