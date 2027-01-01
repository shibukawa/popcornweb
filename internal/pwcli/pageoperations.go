package pwcli

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/shibukawa/popcornweb/internal/pwgen"
	"github.com/shibukawa/tinybind-go/routetree"
	templatehtmlbind "github.com/shibukawa/tinybind-go/templates/htmlbind"
)

// A page's forms post to operations: server-action="users.retire" names a
// tool from the tools/ tree, and the page's POST route runs it as tools/call
// does. These are the generation-time halves of that: which operations
// exist, and whether a form sends what its operation takes.

// pageTool is one operation a form may name, with its arguments.
type pageTool struct {
	ID     string
	Fields []pwgen.InputField
}

// collectPageTools scans the project's tools/ trees.
func collectPageTools(root string, scope generationScope) (map[string]pageTool, error) {
	tools := map[string]pageTool{}
	seen := map[string]bool{}
	err := walkSources(root, scope.Tools, func(path string, entry fs.DirEntry) error {
		directory := filepath.Dir(path)
		if seen[directory] || !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		seen[directory] = true
		purposes := directoryPurposes(root, scope, directory)
		kind, ok := purposes.capabilityKind()
		if !ok || kind != pwgen.KindTool {
			return nil
		}
		capabilities, err := pwgen.ScanCapabilities(directory, kind, purposes.capabilityPrefix)
		if err != nil {
			return err
		}
		for _, capability := range capabilities {
			fields, err := pwgen.InputFields(directory, capability.Input)
			if err != nil {
				return err
			}
			tools[capability.ID] = pageTool{ID: capability.ID, Fields: fields}
		}
		return nil
	})
	return tools, err
}

// pageToolURL is what a lowered server-action carries for the browser
// runtime. A form posts to its own page whatever this says, and a form is the
// only element an operation may sit on, so it is a marker rather than an
// address anything requests.
func pageToolURL(operation string) string { return "/_tool/" + operation }

// checkPageOperations refuses what the operation model replaced, and every
// form that does not send what its operation takes.
func checkPageOperations(result routetree.Result, tools map[string]pageTool, resources map[string]pageResource) error {
	var problems []string
	// A route package's exported handlers used to be server functions, each
	// reachable at its own address whether or not a template named it. An
	// operation is a tool now, so a person and an agent reach the same code.
	for _, action := range result.Actions {
		where := action.RelDir
		if where == "" {
			where = "."
		}
		problems = append(problems, fmt.Sprintf(
			"%s: %s is a server function, which pages no longer have; declare it as a tool in tools/ and name it in server-action",
			where, action.Name))
	}
	for _, route := range result.Routes {
		if problem := refuseRouteLoad(route); problem != "" {
			problems = append(problems, problem)
		}
		access, err := readPageAccess(route.LogicFile)
		if err != nil {
			problems = append(problems, err.Error())
		} else {
			problems = append(problems, checkPageAccess(route.Path, access, routeLoads(route), resources)...)
		}
		for _, form := range route.Capabilities.Forms {
			problems = append(problems, checkOperationForm(route.Path, form, tools)...)
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return errors.New(strings.Join(dedupe(problems), "\n"))
}

func checkOperationForm(route string, form templatehtmlbind.ActionRef, tools map[string]pageTool) []string {
	at := fmt.Sprintf("page %s, component %s, line %d", route, form.Component, form.Pos.Line)
	if form.Element != "form" {
		return []string{fmt.Sprintf("%s: server-action=%q is on a <%s>; an operation is posted by a form, so put it on the <form>", at, form.Handler, form.Element)}
	}
	tool, ok := tools[form.Handler]
	if !ok {
		return []string{fmt.Sprintf("%s: server-action names %q, which no tool declares", at, form.Handler)}
	}
	var problems []string
	takes := map[string]pwgen.InputField{}
	for _, field := range tool.Fields {
		takes[field.Name] = field
	}
	sends := map[string]bool{}
	for _, field := range form.Fields {
		// Names beginning with an underscore are the framework's: the action
		// selector and the CSRF token.
		if strings.HasPrefix(field.Name, "_") {
			continue
		}
		if _, known := takes[field.Name]; !known {
			problems = append(problems, fmt.Sprintf("%s: the form sends %q, which %s does not take", at, field.Name, tool.ID))
			continue
		}
		if !field.Conditional {
			sends[field.Name] = true
		}
	}
	// A form whose controls cannot all be read here may send the rest from a
	// component or a slot, so only a fully visible form is held to this.
	if !form.FieldsIncomplete {
		for _, field := range tool.Fields {
			if field.Required && !sends[field.Name] {
				problems = append(problems, fmt.Sprintf("%s: %s requires %q, which the form does not always send", at, tool.ID, field.Name))
			}
		}
	}
	return problems
}

func dedupe(sorted []string) []string {
	out := sorted[:0]
	for i, value := range sorted {
		if i == 0 || value != sorted[i-1] {
			out = append(out, value)
		}
	}
	return out
}

// refuseRouteLoad refuses a page.go declaring Load. A Load that takes the
// writer and the request owned the page's whole response: it read data no
// Resource exposes, so what a person saw was not what an agent could read.
// Each of its jobs has a place now.
func refuseRouteLoad(route routetree.Route) string {
	if route.LogicFile == "" {
		return ""
	}
	file, err := parser.ParseFile(token.NewFileSet(), route.LogicFile, nil, parser.SkipObjectResolution)
	if err != nil {
		return ""
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if ok && function.Recv == nil && function.Name.Name == "Load" {
			return fmt.Sprintf("%s declares Load, which pages no longer have: read data with a load of a resources/ function, "+
				"change it with a tools/ operation named in server-action, and require sign-in with var Access = pw.PageAccess{SignIn: pw.SignInRequired}", route.LogicFile)
		}
	}
	return ""
}
