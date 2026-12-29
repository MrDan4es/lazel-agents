"""Internal rule that generates a LazelTools registry from Go sources."""

load("@rules_go//go:def.bzl", "GoInfo")

def _lazel_gen_impl(ctx):
    go_info = ctx.attr.library[GoInfo]
    go_srcs = [
        f
        for f in go_info.srcs
        if f.extension == "go" and not f.basename.endswith("_test.go")
    ]
    if not go_srcs:
        fail("%s: library %s has no Go sources to scan" % (ctx.label, ctx.attr.library.label))

    args = ctx.actions.args()
    args.add("-out", ctx.outputs.out.path)
    args.add("-namespace", ctx.attr.tool_name)
    args.add_all(go_srcs)

    ctx.actions.run(
        executable = ctx.executable._generator,
        arguments = [args],
        inputs = go_srcs,
        outputs = [ctx.outputs.out],
        tools = [ctx.executable._generator],
        mnemonic = "LazelToolsGen",
        progress_message = "Generating LazelTools registry %{label}",
    )
    return [DefaultInfo(files = depset([ctx.outputs.out]))]

lazel_gen_rule = rule(
    implementation = _lazel_gen_impl,
    attrs = {
        "library": attr.label(
            mandatory = True,
            providers = [GoInfo],
            doc = "User go_library to scan for //lazel:tool directives.",
        ),
        "tool_name": attr.string(
            mandatory = True,
            doc = "Configuration namespace (lazel_tool target name).",
        ),
        "_generator": attr.label(
            default = Label("//tools/lazelgen:lazelgen"),
            executable = True,
            cfg = "exec",
            allow_single_file = True,
        ),
    },
    outputs = {"out": "%{name}.go"},
    doc = "Generates LazelTools from //lazel:tool directives.",
)
