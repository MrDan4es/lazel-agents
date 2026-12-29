"""Internal rule and macro for building an agent OCI image."""

load("@rules_oci//oci:defs.bzl", "oci_image", "oci_load")
load("@rules_pkg//pkg:tar.bzl", "pkg_tar")
load(":providers.bzl", "AgentPluginInfo", "AgentToolInfo")

# Keep in sync with the oci.pull() call in MODULE.bazel.
# Label() resolves the repository in this module's repo mapping, so consumers
# do not need to import @distroless_static_linux_amd64 themselves.
BASE_IMAGE_REPO = Label("@distroless_static_linux_amd64")
BASE_IMAGE_NAME = "gcr.io/distroless/static-debian12:nonroot"
BASE_IMAGE_DIGEST = "sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab"
IMAGE_VERSION = "0.3.0"
NON_ROOT_USER = "65532"

def _single_line(value):
    return value.replace("\r", " ").replace("\n", " ")

def _image_labels_impl(ctx):
    args = ctx.actions.args()
    args.add("-out", ctx.outputs.labels.path)
    for key in sorted(ctx.attr.labels.keys()):
        args.add("-label", "%s=%s" % (key, ctx.attr.labels[key]))
    inputs = list(ctx.files.sources)
    for tool in ctx.attr.tools:
        info = tool[AgentToolInfo]
        if info.config_defaults:
            inputs.append(info.config_defaults)
    for plugin in ctx.attr.plugins:
        info = plugin[AgentPluginInfo]
        if info.config_defaults:
            inputs.append(info.config_defaults)
    args.add_all(inputs)

    ctx.actions.run(
        executable = ctx.executable._validator,
        arguments = [args],
        inputs = inputs,
        outputs = [ctx.outputs.labels],
        tools = [ctx.executable._validator],
        mnemonic = "LazelImageLabels",
        progress_message = "Validating agent image metadata %{label}",
    )
    return [DefaultInfo(files = depset([ctx.outputs.labels]))]

_image_labels = rule(
    implementation = _image_labels_impl,
    attrs = {
        "labels": attr.string_dict(),
        "sources": attr.label_list(allow_files = True),
        "tools": attr.label_list(providers = [AgentToolInfo]),
        "plugins": attr.label_list(providers = [AgentPluginInfo]),
        "_validator": attr.label(
            default = Label("//tools/validator:validator"),
            executable = True,
            cfg = "exec",
            allow_single_file = True,
        ),
    },
    outputs = {"labels": "%{name}.labels.txt"},
)

def lazel_image(
        name,
        binary,
        agent_name,
        description = "",
        model = "",
        env_prefix = "LAZEL",
        config_defaults = None,
        descriptor = None,
        tools = None,
        plugins = None,
        visibility = None):
    """Declares OCI image, tarball and validation targets for an agent.

    Creates:
        :<name>_image          OCI image (distroless/static, linux/amd64)
        :<name>_image_tarball  docker-loadable tarball (oci_load output group)
        :<name>_image_load     runnable oci_load target for the same image

    Metadata/config sources are scanned for obvious secrets before labels are
    generated, so building the image fails if a non-empty secret-like value is
    found in config_defaults or descriptor.
    """
    visibility = visibility or ["//visibility:public"]

    # Binary layer: the agent binary becomes /agent in the image rootfs.
    pkg_tar(
        name = name + "_image_layer",
        files = {binary: "agent"},
        package_dir = "/",
        mode = "0555",
        visibility = ["//visibility:private"],
    )

    labels = {
        "org.opencontainers.image.title": _single_line(agent_name),
        "org.opencontainers.image.version": IMAGE_VERSION,
        "org.opencontainers.image.base.name": BASE_IMAGE_NAME,
        "org.opencontainers.image.base.digest": BASE_IMAGE_DIGEST,
        "io.lazel.agents.name": _single_line(agent_name),
        "io.lazel.agents.env_prefix": env_prefix,
    }
    if description:
        labels["org.opencontainers.image.description"] = _single_line(description)
    if model:
        labels["io.lazel.agents.model"] = _single_line(model)

    sources = []
    if descriptor:
        sources.append(descriptor)
    if config_defaults:
        sources.append(config_defaults)

    _image_labels(
        name = name + "_image_labels",
        labels = labels,
        sources = sources,
        tools = tools or [],
        plugins = plugins or [],
        visibility = ["//visibility:private"],
    )

    oci_image(
        name = name + "_image",
        base = BASE_IMAGE_REPO,
        tars = [":" + name + "_image_layer"],
        entrypoint = ["/agent"],
        user = NON_ROOT_USER,
        labels = ":" + name + "_image_labels",
        visibility = visibility,
    )

    oci_load(
        name = name + "_image_load",
        image = ":" + name + "_image",
        repo_tags = [agent_name + ":latest"],
        visibility = visibility,
    )

    native.filegroup(
        name = name + "_image_tarball",
        srcs = [":" + name + "_image_load"],
        output_group = "tarball",
        visibility = visibility,
    )
