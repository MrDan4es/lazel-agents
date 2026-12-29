// Command lazelgen generates LazelTools registries from Go functions marked
// with a //lazel:tool directive. It is a build-time tool: it parses Go source
// AST, extracts function metadata and emits only the registry, leaving tool
// implementations untouched.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

var toolNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type toolSpec struct {
	funcName     string
	receiverType string
	name         string
	description  string
	hasConfig    bool
	pos          token.Position
}

type parseResult struct {
	packageName string
	tools       []toolSpec
	hasLazel    bool
	lazelPos    token.Position
}

func quotedTypes(types []string) string {
	var parts []string
	// The cleanup loop must run in reverse creation order; LazelTools
	// creates types in sorted order, so reverse the slice here.
	for i := len(types) - 1; i >= 0; i-- {
		parts = append(parts, strconv.Quote(types[i]))
	}
	return strings.Join(parts, ", ")
}

func lowerCamel(name string) string {
	if name == "" {
		return ""
	}
	runes := []rune(name)
	runes[0] = unicode.ToLower(runes[0])
	return string(runes)
}

func snakeCase(name string) string {
	runes := []rune(name)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parseDirective(doc *ast.CommentGroup) (found bool, override string, description string, err error) {
	if doc == nil {
		return false, "", "", nil
	}
	var descLines []string
	for _, c := range doc.List {
		text := c.Text
		if strings.HasPrefix(text, "//") {
			text = strings.TrimPrefix(text, "//")
			if strings.HasPrefix(text, " ") {
				text = text[1:]
			}
		} else {
			text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/"))
		}

		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "lazel:tool") {
			rest := trimmed[len("lazel:tool"):]
			if rest == "" || unicode.IsSpace(rune(rest[0])) {
				if found {
					return false, "", "", fmt.Errorf("duplicate //lazel:tool directive")
				}
				found = true
				for _, field := range strings.Fields(rest) {
					if !strings.HasPrefix(field, "name=") {
						return false, "", "", fmt.Errorf("unknown //lazel:tool option %q", field)
					}
					override = strings.TrimPrefix(field, "name=")
					if override == "" {
						return false, "", "", fmt.Errorf("//lazel:tool name=... must not be empty")
					}
				}
				continue
			}
		}
		descLines = append(descLines, strings.TrimRight(text, " \t"))
	}

	for len(descLines) > 0 && strings.TrimSpace(descLines[0]) == "" {
		descLines = descLines[1:]
	}
	for len(descLines) > 0 && strings.TrimSpace(descLines[len(descLines)-1]) == "" {
		descLines = descLines[:len(descLines)-1]
	}
	description = strings.Join(descLines, "\n")
	if found && strings.TrimSpace(description) == "" {
		return false, "", "", fmt.Errorf("//lazel:tool requires a GoDoc description")
	}
	return found, override, description, nil
}

func isContextContext(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "context" && sel.Sel.Name == "Context"
}

func isErrorType(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "error"
}

func isPointerType(expr ast.Expr) bool {
	_, ok := expr.(*ast.StarExpr)
	return ok
}

func isDepsType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Deps"
}

func flattenParams(params *ast.FieldList) ([]ast.Expr, error) {
	if params == nil {
		return nil, nil
	}
	var out []ast.Expr
	for _, field := range params.List {
		if field.Type == nil {
			continue
		}
		if ell, ok := field.Type.(*ast.Ellipsis); ok {
			_ = ell
			return nil, fmt.Errorf("variadic parameters are not supported")
		}
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			out = append(out, field.Type)
		}
	}
	return out, nil
}

func parseToolDecl(fset *token.FileSet, decl *ast.FuncDecl) (*toolSpec, bool, error) {
	if decl.Doc == nil {
		return nil, false, nil
	}
	found, override, description, err := parseDirective(decl.Doc)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", fset.Position(decl.Pos()), err)
	}
	if !found {
		return nil, false, nil
	}
	pos := fset.Position(decl.Pos())
	receiverType := ""
	if decl.Recv != nil {
		if len(decl.Recv.List) != 1 {
			return nil, false, fmt.Errorf("%s: method must have a single receiver", pos)
		}
		star, ok := decl.Recv.List[0].Type.(*ast.StarExpr)
		if !ok {
			return nil, false, fmt.Errorf("%s: method receiver must be a pointer (*Type)", pos)
		}
		id, ok := star.X.(*ast.Ident)
		if !ok {
			return nil, false, fmt.Errorf("%s: method receiver must be a named type (*Type)", pos)
		}
		receiverType = id.Name
	}
	if decl.Type.TypeParams != nil && len(decl.Type.TypeParams.List) > 0 {
		return nil, false, fmt.Errorf("%s: generic functions cannot be marked //lazel:tool", pos)
	}

	paramTypes, err := flattenParams(decl.Type.Params)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", pos, err)
	}
	if len(paramTypes) != 2 && len(paramTypes) != 3 {
		return nil, false, fmt.Errorf("%s: tool function must have signature (context.Context, In) or (context.Context, In, *Config)", pos)
	}
	if !isContextContext(paramTypes[0]) {
		return nil, false, fmt.Errorf("%s: first parameter must be context.Context", pos)
	}
	hasConfig := len(paramTypes) == 3
	if hasConfig && !isPointerType(paramTypes[2]) {
		return nil, false, fmt.Errorf("%s: third parameter must be *Config", pos)
	}

	if decl.Type.Results == nil {
		return nil, false, fmt.Errorf("%s: tool function must return (Out, error)", pos)
	}
	var resultTypes []ast.Expr
	for _, field := range decl.Type.Results.List {
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			resultTypes = append(resultTypes, field.Type)
		}
	}
	if len(resultTypes) != 2 || !isErrorType(resultTypes[1]) {
		return nil, false, fmt.Errorf("%s: tool function must return (Out, error)", pos)
	}

	name := override
	if name == "" {
		name = snakeCase(decl.Name.Name)
	}
	if !toolNameRe.MatchString(name) {
		return nil, false, fmt.Errorf("%s: invalid tool name %q (expected [a-z][a-z0-9_]*)", pos, name)
	}
	return &toolSpec{
		funcName:     decl.Name.Name,
		receiverType: receiverType,
		name:         name,
		description:  description,
		hasConfig:    hasConfig,
		pos:          pos,
	}, true, nil
}

// constructorType recognizes the conventional constructor
// func NewType(deps lazeltool.Deps) (*Type, error).
func constructorType(decl *ast.FuncDecl) (string, bool) {
	if decl.Recv != nil || !strings.HasPrefix(decl.Name.Name, "New") {
		return "", false
	}
	typeName := strings.TrimPrefix(decl.Name.Name, "New")
	if typeName == "" {
		return "", false
	}
	params, err := flattenParams(decl.Type.Params)
	if err != nil || len(params) != 1 || !isDepsType(params[0]) {
		return "", false
	}
	if decl.Type.Results == nil {
		return "", false
	}
	var results []ast.Expr
	for _, field := range decl.Type.Results.List {
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for i := 0; i < count; i++ {
			results = append(results, field.Type)
		}
	}
	if len(results) != 2 || !isErrorType(results[1]) {
		return "", false
	}
	star, ok := results[0].(*ast.StarExpr)
	if !ok {
		return "", false
	}
	id, ok := star.X.(*ast.Ident)
	if !ok || id.Name != typeName {
		return "", false
	}
	return typeName, true
}

func parsePackage(fset *token.FileSet, files []*ast.File) (*parseResult, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("no Go source files to scan")
	}
	res := &parseResult{packageName: files[0].Name.Name}
	for _, f := range files[1:] {
		if f.Name.Name != res.packageName {
			return nil, fmt.Errorf("%s: package %q differs from %q", fset.Position(f.Name.Pos()), f.Name.Name, res.packageName)
		}
	}

	seenNames := map[string]token.Position{}
	constructors := map[string]token.Position{}
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fn.Recv == nil && fn.Name.Name == "LazelTools" {
				res.hasLazel = true
				res.lazelPos = fset.Position(fn.Pos())
			}
			if typeName, ok := constructorType(fn); ok {
				if prev, dup := constructors[typeName]; dup {
					return nil, fmt.Errorf("%s: duplicate constructor for %s (already declared at %s)", fset.Position(fn.Pos()), typeName, prev)
				}
				constructors[typeName] = fset.Position(fn.Pos())
			}
			spec, found, err := parseToolDecl(fset, fn)
			if err != nil {
				return nil, err
			}
			if !found {
				continue
			}
			if prev, dup := seenNames[spec.name]; dup {
				return nil, fmt.Errorf("%s: duplicate tool name %q (already declared at %s)", spec.pos, spec.name, prev)
			}
			seenNames[spec.name] = spec.pos
			res.tools = append(res.tools, *spec)
		}
	}
	for _, tool := range res.tools {
		if tool.receiverType == "" {
			continue
		}
		if _, ok := constructors[tool.receiverType]; !ok {
			return nil, fmt.Errorf("%s: receiver type %s has no constructor func New%s(deps lazeltool.Deps) (*%s, error)",
				tool.pos, tool.receiverType, tool.receiverType, tool.receiverType)
		}
	}
	sort.Slice(res.tools, func(i, j int) bool { return res.tools[i].name < res.tools[j].name })
	return res, nil
}

func generate(fset *token.FileSet, files []*ast.File, namespace string) ([]byte, error) {
	res, err := parsePackage(fset, files)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("// Code generated by lazelgen. DO NOT EDIT.\n\n")
	b.WriteString("package " + res.packageName + "\n")

	if len(res.tools) == 0 {
		if !res.hasLazel {
			return nil, fmt.Errorf("no //lazel:tool directives and no manual LazelTools function found")
		}
		return []byte(b.String()), nil
	}
	if res.hasLazel {
		return nil, fmt.Errorf("%s: manual LazelTools conflicts with //lazel:tool directives", res.lazelPos)
	}
	if strings.TrimSpace(namespace) == "" {
		namespace = ""
	}

	receiverTypes := map[string]bool{}
	for _, tool := range res.tools {
		if tool.receiverType != "" {
			receiverTypes[tool.receiverType] = true
		}
	}
	types := make([]string, 0, len(receiverTypes))
	for typ := range receiverTypes {
		types = append(types, typ)
	}
	sort.Strings(types)

	imports := "\nimport \"github.com/mrdan4es/lazel-agents/runtime/lazeltool\"\n\n"
	if len(types) > 0 {
		imports = "\nimport (\n\t\"context\"\n\t\"errors\"\n\n\t\"github.com/mrdan4es/lazel-agents/runtime/lazeltool\"\n)\n\n"
	} else {
		imports = "\nimport (\n\t\"context\"\n\n\t\"github.com/mrdan4es/lazel-agents/runtime/lazeltool\"\n)\n\n"
	}
	b.WriteString(imports)
	if len(types) > 0 {
		b.WriteString("var lazeltoolInstances = map[string]any{}\n\n")
	}
	b.WriteString("func LazelTools(deps lazeltool.Deps) ([]lazeltool.Tool, error) {\n")
	instances := map[string]string{}
	usedNames := map[string]bool{
		"deps":      true,
		"err":       true,
		"lazeltool": true,
	}
	for i := range res.tools {
		usedNames[fmt.Sprintf("tool%d", i)] = true
	}
	for i, typ := range types {
		inst := lowerCamel(typ)
		if inst == "" || usedNames[inst] {
			n := i
			for {
				inst = fmt.Sprintf("instance%d", n)
				if !usedNames[inst] {
					break
				}
				n++
			}
		}
		usedNames[inst] = true
		instances[typ] = inst
		fmt.Fprintf(&b, "\t%s, err := New%s(deps)\n", inst, typ)
		b.WriteString("\tif err != nil {\n\t\treturn nil, err\n\t}\n")
		fmt.Fprintf(&b, "\tlazeltoolInstances[%s] = %s\n", strconv.Quote(typ), inst)
	}

	var toolVars []string
	for i, tool := range res.tools {
		varName := fmt.Sprintf("tool%d", i)
		toolVars = append(toolVars, varName)
		desc := strconv.Quote(tool.description)
		name := strconv.Quote(tool.name)
		call := tool.funcName
		if tool.receiverType != "" {
			call = instances[tool.receiverType] + "." + tool.funcName
		}
		if tool.hasConfig {
			fmt.Fprintf(&b, "\t%s, err := lazeltool.FuncWithConfig(deps, %s, %s, %s, %s)\n",
				varName, strconv.Quote(namespace), name, desc, call)
		} else {
			fmt.Fprintf(&b, "\t%s, err := lazeltool.Func(%s, %s, %s)\n",
				varName, name, desc, call)
		}
		b.WriteString("\tif err != nil {\n\t\treturn nil, err\n\t}\n")
	}
	b.WriteString("\treturn []lazeltool.Tool{" + strings.Join(toolVars, ", ") + "}, nil\n")
	b.WriteString("}\n")

	// LazelCleanup is always generated so the bootstrap can reference it
	// uniformly; without stateful method tools it is a no-op.
	b.WriteString("\n// LazelCleanup stops and closes tool instances created by LazelTools.\n")
	b.WriteString("func LazelCleanup(ctx context.Context) error {\n")
	if len(types) > 0 {
		b.WriteString("\tvar errs []error\n")
		b.WriteString("\tfor _, name := range []string{" + quotedTypes(types) + "} {\n")
		b.WriteString("\t\tinst, ok := lazeltoolInstances[name]\n")
		b.WriteString("\t\tif !ok {\n\t\t\tcontinue\n\t\t}\n")
		b.WriteString("\t\tif h, ok := inst.(interface{ OnStop(context.Context) error }); ok {\n")
		b.WriteString("\t\t\tif err := h.OnStop(ctx); err != nil {\n\t\t\t\terrs = append(errs, err)\n\t\t\t}\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t\tif c, ok := inst.(interface{ Close() error }); ok {\n")
		b.WriteString("\t\t\tif err := c.Close(); err != nil {\n\t\t\t\terrs = append(errs, err)\n\t\t\t}\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t\tdelete(lazeltoolInstances, name)\n")
		b.WriteString("\t}\n")
		b.WriteString("\treturn errors.Join(errs...)\n")
	} else {
		b.WriteString("\treturn nil\n")
	}
	b.WriteString("}\n")

	formatted, err := format.Source([]byte(b.String()))
	if err != nil {
		return nil, fmt.Errorf("format generated code: %w", err)
	}
	return formatted, nil
}

func run(args []string) error {
	fs := flag.NewFlagSet("lazelgen", flag.ContinueOnError)
	out := fs.String("out", "", "path to the generated Go file")
	namespace := fs.String("namespace", "", "tool configuration namespace (lazel_tool target name)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		return fmt.Errorf("-out is required")
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("at least one Go source file is required")
	}

	fset := token.NewFileSet()
	files := make([]*ast.File, 0, fs.NArg())
	for _, path := range fs.Args() {
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		files = append(files, f)
	}
	content, err := generate(fset, files, *namespace)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, content, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", *out, err)
	}
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "lazelgen:", err)
		os.Exit(1)
	}
}
