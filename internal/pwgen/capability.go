package pwgen

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinybind-go/generator"
)

// Capabilities are the Resources and Tools of a resources/ or tools/ tree.
// docs/design/mcp-first-architecture.md section 3 sets the rules, and this
// file enforces them.
//
// The tree is the declaration. A file names its operation, so
// tools/users/retire.go declares Retire, whose ID is users.retire. Nothing else
// in the tree may be exported as a function, because anything exported here
// would be one rename away from being published to every agent that connects.
// The generator therefore refuses rather than guesses, and says what to do.
//
// The scan is syntactic. It runs before type-checking, because what it finds
// (the input and output type names) is what the type-checking run is asked to
// generate codecs and schemas for.

// CapabilityKind is which tree a directory belongs to.
type CapabilityKind int

const (
	KindResource CapabilityKind = iota
	KindTool
)

func (k CapabilityKind) String() string {
	if k == KindResource {
		return "resource"
	}
	return "tool"
}

// CapabilityFileName is the registration each capability directory gets.
const CapabilityFileName = "capabilities_pw_gen.go"

// Capability is one operation found in a tree.
type Capability struct {
	Kind CapabilityKind
	// ID is the operation ID, such as users.retire.
	ID string
	// Func is the author's function, such as Retire.
	Func string
	// File is the source file, for messages.
	File string
	// Description is the function's doc comment.
	Description string
	// Input and Output are the type names, declared in this package. For a
	// tool returning pw.ToolResult[T], Output is T and Summary is set.
	Input   string
	Output  string
	Summary bool
	// URI is a resource's template, from <Func>URI.
	URI string

	Title       string
	Scope       string
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
	AppOnly     bool
	Public      bool
	// PersonalData is <Func>Options.PersonalData.
	PersonalData bool
	// Approval is <Func>Options.Approval.
	Approval bool
	// Asks is set when the file calls pw.Confirm: the tool asks the person
	// from inside, so it is never bundled with others.
	Asks bool
	// Page is <Func>Options.Page, a page-tree path pattern.
	Page string
	// Authorize is set when <Func>Options names an Authorize function, which
	// the registration references at run time rather than reading it here.
	Authorize bool
}

// TypeRequests are what the type-checking run must generate for these
// capabilities: a validating object binder and a schema for each input, and
// an encoder and a schema for each output.
func TypeRequests(capabilities []Capability) []generator.TypeRequest {
	var requests []generator.TypeRequest
	for _, c := range capabilities {
		requests = append(requests,
			generator.TypeRequest{Name: c.Input, Want: generator.WantDecodeObject | generator.WantSchema},
			generator.TypeRequest{Name: c.Output, Want: generator.WantEncode | generator.WantSchema})
	}
	return requests
}

// ScanCapabilities reads one directory of a tree. prefix is the directory's
// path below the tree root, dot-separated, empty at the root itself.
func ScanCapabilities(directory string, kind CapabilityKind, prefix string) ([]Capability, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	type parsed struct {
		name string
		file *ast.File
	}
	var files []parsed
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_pw_gen.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(directory, name), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		files = append(files, parsed{name, file})
	}
	structs := map[string]bool{}
	for _, f := range files {
		for _, decl := range f.file.Decls {
			general, ok := decl.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE {
				continue
			}
			for _, spec := range general.Specs {
				if typeSpec, ok := spec.(*ast.TypeSpec); ok {
					if _, isStruct := typeSpec.Type.(*ast.StructType); isStruct && typeSpec.Assign == 0 {
						structs[typeSpec.Name.Name] = true
					}
				}
			}
		}
	}

	var capabilities []Capability
	for _, f := range files {
		base := strings.TrimSuffix(f.name, ".go")
		want := operationFunc(base)
		path := filepath.Join(directory, f.name)
		var found *ast.FuncDecl
		for _, decl := range f.file.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Recv != nil || !function.Name.IsExported() {
				continue
			}
			if function.Name.Name != want {
				return nil, fmt.Errorf("%s: exported function %s is not this file's %s. In a %s tree, a file exports one function, named after the file (%s), so nothing is published by accident; unexport %s or move it out of the tree",
					path, function.Name.Name, kind, kind, want, function.Name.Name)
			}
			found = function
		}
		if found == nil {
			continue // a file of helpers, types and unexported code
		}
		capability := Capability{
			Kind: kind, ID: joinID(prefix, base), Func: want, File: path,
			Description: strings.TrimSpace(found.Doc.Text()),
			// The cautious defaults, which options may relax.
			Destructive: kind == KindTool, OpenWorld: true,
		}
		if err := readSignature(path, found, kind, structs, &capability); err != nil {
			return nil, err
		}
		if err := readDeclarations(path, f.file, kind, &capability); err != nil {
			return nil, err
		}
		if callsConfirm(f.file) {
			if kind != KindTool {
				return nil, fmt.Errorf("%s: a Resource cannot call pw.Confirm. Reading changes nothing, so there is nothing to agree to, and a read an agent cannot finish alone would not be a read; ask in the Tool that changes something", path)
			}
			capability.Asks = true
		}
		capabilities = append(capabilities, capability)
	}
	sort.Slice(capabilities, func(i, j int) bool { return capabilities[i].ID < capabilities[j].ID })
	return capabilities, nil
}

// operationFunc maps a file name to the function it must declare:
// retire → Retire, list_teams → ListTeams.
func operationFunc(base string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(base, func(r rune) bool { return r == '_' || r == '-' }) {
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		b.WriteString(string(runes))
	}
	return b.String()
}

func joinID(prefix, base string) string {
	if prefix == "" {
		return base
	}
	return prefix + "." + base
}

func readSignature(path string, function *ast.FuncDecl, kind CapabilityKind, structs map[string]bool, c *Capability) error {
	shape := fmt.Sprintf("func %s(ctx context.Context, in %sInput) (%sOutput, error)", c.Func, c.Func, c.Func)
	wrong := func(why string) error {
		return fmt.Errorf("%s: %s %s must have the shape %s: %s", path, kind, c.Func, shape, why)
	}
	params := fieldTypes(function.Type.Params)
	if len(params) != 2 || !isSelector(params[0], "context", "Context") {
		return wrong("it takes a context.Context and one input struct")
	}
	input, ok := params[1].(*ast.Ident)
	if !ok {
		return wrong("the input must be a struct type declared in this package")
	}
	results := fieldTypes(function.Type.Results)
	if len(results) != 2 || !isIdent(results[1], "error") {
		return wrong("it returns one result and an error")
	}
	output := results[0]
	if index, ok := output.(*ast.IndexExpr); ok && isSelector(index.X, "pw", "ToolResult") {
		if kind != KindTool {
			return wrong("pw.ToolResult is a tool's result; a resource returns its output type")
		}
		c.Summary = true
		output = index.Index
	}
	outputName, ok := output.(*ast.Ident)
	if !ok {
		return wrong("the output must be a struct type declared in this package")
	}
	for _, name := range []string{input.Name, outputName.Name} {
		if !structs[name] {
			// tinybind generates codecs and schemas for a type declared in the
			// package being generated, which is what keeps them reflection-free.
			return fmt.Errorf("%s: %s %s uses %s, which must be a struct type declared in this package (not an alias, and not another package's type; wrap it in a struct here)",
				path, kind, c.Func, name)
		}
	}
	c.Input, c.Output = input.Name, outputName.Name
	return nil
}

func fieldTypes(list *ast.FieldList) []ast.Expr {
	if list == nil {
		return nil
	}
	var types []ast.Expr
	for _, field := range list.List {
		count := max(len(field.Names), 1)
		for range count {
			types = append(types, field.Type)
		}
	}
	return types
}

func isSelector(expr ast.Expr, pkg, name string) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := selector.X.(*ast.Ident)
	return ok && x.Name == pkg && selector.Sel.Name == name
}

func isIdent(expr ast.Expr, name string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == name
}

// readDeclarations reads <Func>URI and <Func>Options. Both are read from
// source, so their values must be literals: what the generator sees has to be
// what runs.
func readDeclarations(path string, file *ast.File, kind CapabilityKind, c *Capability) error {
	uriName, optionsName := c.Func+"URI", c.Func+"Options"
	sawURI := false
	for _, decl := range file.Decls {
		general, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range general.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range value.Names {
				if i >= len(value.Values) {
					continue
				}
				switch name.Name {
				case uriName:
					if kind != KindResource {
						return fmt.Errorf("%s: %s: only a resource has a URI template", path, uriName)
					}
					literal, err := stringLiteral(value.Values[i])
					if err != nil {
						return fmt.Errorf("%s: %s must be a string literal", path, uriName)
					}
					if err := pwruntime.ValidateURITemplate(literal); err != nil {
						return fmt.Errorf("%s: %s: %w", path, uriName, err)
					}
					c.URI, sawURI = literal, true
				case optionsName:
					if err := readOptions(path, optionsName, value.Values[i], kind, c); err != nil {
						return err
					}
				}
			}
		}
	}
	if kind == KindResource && !sawURI {
		return fmt.Errorf("%s: resource %s needs a URI template: const %s = %q", path, c.Func, uriName, strings.ReplaceAll(c.ID, ".", "/"))
	}
	return nil
}

func stringLiteral(expr ast.Expr) (string, error) {
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", fmt.Errorf("not a string literal")
	}
	return strconv.Unquote(literal.Value)
}

func boolLiteral(expr ast.Expr) (bool, bool) {
	ident, ok := expr.(*ast.Ident)
	if !ok || (ident.Name != "true" && ident.Name != "false") {
		return false, false
	}
	return ident.Name == "true", true
}

func readOptions(path, name string, expr ast.Expr, kind CapabilityKind, c *Capability) error {
	want := "ToolOptions"
	if kind == KindResource {
		want = "ResourceOptions"
	}
	literal, ok := expr.(*ast.CompositeLit)
	if !ok || !isSelector(literal.Type, "pw", want) {
		return fmt.Errorf("%s: %s must be a pw.%s{...} literal", path, name, want)
	}
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return fmt.Errorf("%s: %s: name each field, as in Scope: \"users:write\"", path, name)
		}
		key, _ := pair.Key.(*ast.Ident)
		if key == nil {
			return fmt.Errorf("%s: %s: unexpected key", path, name)
		}
		notLiteral := fmt.Errorf("%s: %s.%s must be a literal, because pw generate reads it from source", path, name, key.Name)
		setString := func(target *string) error {
			value, err := stringLiteral(pair.Value)
			if err != nil {
				return notLiteral
			}
			*target = value
			return nil
		}
		setBool := func(target *bool) error {
			value, ok := boolLiteral(pair.Value)
			if !ok {
				return notLiteral
			}
			*target = value
			return nil
		}
		var err error
		switch {
		case key.Name == "Title":
			err = setString(&c.Title)
		case key.Name == "Scope":
			err = setString(&c.Scope)
		case kind == KindTool && key.Name == "Effect":
			switch {
			case isSelector(pair.Value, "pw", "EffectDestructive"):
				c.Destructive = true
			case isSelector(pair.Value, "pw", "EffectAdditive"):
				c.Destructive = false
			default:
				err = fmt.Errorf("%s: %s.Effect must be pw.EffectDestructive or pw.EffectAdditive", path, name)
			}
		case kind == KindTool && key.Name == "Idempotent":
			err = setBool(&c.Idempotent)
		case kind == KindTool && key.Name == "ClosedWorld":
			var closed bool
			err = setBool(&closed)
			c.OpenWorld = !closed
		case kind == KindTool && key.Name == "AppOnly":
			err = setBool(&c.AppOnly)
		case kind == KindResource && key.Name == "Public":
			err = setBool(&c.Public)
		case kind == KindTool && key.Name == "Approval":
			err = setBool(&c.Approval)
		case key.Name == "PersonalData":
			err = setBool(&c.PersonalData)
		case key.Name == "Page":
			err = setString(&c.Page)
			if err == nil && !strings.HasPrefix(c.Page, "/") {
				err = fmt.Errorf("%s: %s.Page must be a path of this site's page tree, such as \"/rooms/{id}\"", path, name)
			}
		case key.Name == "Authorize":
			// A function, so it is not read here: the registration refers to
			// it, and the compiler checks its type.
			c.Authorize = true
		default:
			err = fmt.Errorf("%s: pw.%s has no field %s", path, want, key.Name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// CapabilityRegistration writes the init that registers a directory's
// capabilities with pwruntime. Each closure wraps the author's function
// between tinybind's generated BindObject on the way in and the type's
// jsonbind encoder on the way out.
func CapabilityRegistration(packageName, importPath string, capabilities []Capability) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by pw generate; DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", packageName)
	b.WriteString("import (\n\t\"context\"\n\t\"errors\"\n\n")
	b.WriteString("\t\"github.com/shibukawa/popcornweb/pwruntime\"\n\t\"github.com/shibukawa/tinybind-go/jsonbind\"\n)\n\n")
	b.WriteString("func init() {\n")
	for _, c := range capabilities {
		input := generator.ObjectBindFuncName(c.Input)
		inputSchema := generator.SchemaConstName(c.Input)
		outputSchema := generator.SchemaConstName(c.Output)
		switch c.Kind {
		case KindTool:
			visibility := "pwruntime.VisibleToModelAndApp"
			if c.AppOnly {
				visibility = "pwruntime.VisibleToAppOnly"
			}
			structured, text, next := "out", `""`, `""`
			if c.Summary {
				structured, text, next = "out.Structured", "out.Text", "out.Next"
			}
			fmt.Fprintf(&b, `	pwruntime.RegisterTool(pwruntime.Tool{
		Name:         %q,
		Title:        %q,
		Description:  %q,
		InputSchema:  %s,
		OutputSchema: %s,
		Annotations:  pwruntime.Annotations{Destructive: %t, Idempotent: %t, OpenWorld: %t},
		Scope:        %q,%s
		Page:         %q,
		Visibility:   %s,
		PersonalData: %t,
		Approval:     %t,%s
		Call: func(ctx context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			in, err := %s(arguments)
			if err != nil {
				return pwruntime.ToolOutcome{}, &pwruntime.ArgumentError{Err: err}
			}
			out, err := %s(ctx, in)
			if err != nil {
				return pwruntime.ToolOutcome{}, err
			}
			encode, ok := jsonbind.AppendFuncFor[%s]()
			if !ok {
				return pwruntime.ToolOutcome{}, errors.New("pw generate: no JSON encoder for %s")
			}
			return pwruntime.ToolOutcome{Structured: encode(nil, %s), Text: %s, Next: %s}, nil
		},
	})
`, c.ID, c.Title, c.Description, inputSchema, outputSchema, c.Destructive, c.Idempotent, c.OpenWorld,
				c.Scope, authorizeField(c), c.Page, visibility, c.PersonalData, c.Approval, asksField(c), input, c.Func, c.Output, c.Output, structured, text, next)
		case KindResource:
			fmt.Fprintf(&b, `	pwruntime.RegisterResource(pwruntime.Resource{
		Name:         %q,
		Title:        %q,
		Description:  %q,
		URITemplate:  %q,
		Callee:       %q,
		InputSchema:  %s,
		OutputSchema: %s,
		Scope:        %q,%s
		Page:         %q,
		Public:       %t,
		PersonalData: %t,
		Read: func(ctx context.Context, arguments []byte) ([]byte, error) {
			in, err := %s(arguments)
			if err != nil {
				return nil, &pwruntime.ArgumentError{Err: err}
			}
			out, err := %s(ctx, in)
			if err != nil {
				return nil, err
			}
			encode, ok := jsonbind.AppendFuncFor[%s]()
			if !ok {
				return nil, errors.New("pw generate: no JSON encoder for %s")
			}
			return encode(nil, out), nil
		},
	})
`, c.ID, c.Title, c.Description, c.URI, importPath+"."+c.Func, inputSchema, outputSchema, c.Scope, authorizeField(c), c.Page, c.Public, c.PersonalData,
				input, c.Func, c.Output, c.Output)
		}
	}
	b.WriteString("}\n")
	return format.Source(b.Bytes())
}

// authorizeField is the registration's Authorize line, which refers to the
// author's <Func>Options.Authorize.
// callsConfirm reports whether the file calls Confirm from the pw package,
// under whatever name it imports it. A call from a helper in another file is
// not seen, so keep the question in the tool's own file.
func callsConfirm(file *ast.File) bool {
	names := map[string]bool{}
	for _, spec := range file.Imports {
		if strings.Trim(spec.Path.Value, "`\"") != "github.com/shibukawa/popcornweb/pw" {
			continue
		}
		name := "pw"
		if spec.Name != nil {
			name = spec.Name.Name
		}
		names[name] = true
	}
	if len(names) == 0 {
		return false
	}
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		if found {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Confirm" {
			return true
		}
		if ident, ok := selector.X.(*ast.Ident); ok && names[ident.Name] {
			found = true
		}
		return true
	})
	return found
}

func asksField(c Capability) string {
	if !c.Asks {
		return ""
	}
	return "\n\t\tAsks:         true,"
}

func authorizeField(c Capability) string {
	if !c.Authorize {
		return ""
	}
	return "\n\t\tAuthorize:    " + c.Func + "Options.Authorize,"
}
