package pwgen

import (
	"bytes"
	"fmt"
	"go/format"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/shibukawa/tinybind-go/routetree"
)

// PageViewsOutput is the file in a page tree's root that registers the tree's
// routes for MCP Apps.
const PageViewsOutput = "views_pw_gen.go"

// queryLookup finds the query inputs a generated decoder reads. The decoder is
// emitted through this framework's own accessors (Symbols.QueryLookup and
// QueryLookupAll on pw or pwfast), so the call shape is fixed.
var queryLookup = regexp.MustCompile(`\.QueryLookup(?:All)?\(query, "([^"]+)"\)`)

// PageViews writes a tree root's registration with pwruntime.RegisterPageRoutes:
// each route's path, the query inputs its page reads, and the operations its
// forms name. An MCP App fills a page's address from a tool's arguments and
// result by those names, and a view's form reaches only those operations, as
// the page's own POST route does. The file names nothing transport-specific,
// so one serves both builds.
//
// decoders maps a route's directory to its generated decoder's source.
// packageName is the tree root's package. It returns false for a tree with no
// routes.
func PageViews(treeRoot, packageName string, routes []routetree.Route, decoders map[string][]byte) (routetree.Generated, bool, error) {
	if len(routes) == 0 {
		return routetree.Generated{}, false, nil
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\n\npackage %s\n\n", PageGeneratedHeader, packageName)
	b.WriteString("import \"github.com/shibukawa/popcornweb/pwruntime\"\n\n")
	b.WriteString("// The tree's routes, as an MCP App reaches its pages.\n")
	b.WriteString("func init() {\n\tpwruntime.RegisterPageRoutes([]pwruntime.PageRoute{\n")
	for _, route := range routes {
		var query []string
		for _, match := range queryLookup.FindAllSubmatch(decoders[filepath.Clean(route.Dir)], -1) {
			if name := string(match[1]); !slices.Contains(query, name) {
				query = append(query, name)
			}
		}
		// Only the page's own loads: a layout's load, such as the signed-in
		// account, is shared by every route below it and says nothing about
		// which page a Resource belongs to.
		var loads []string
		for _, load := range route.Capabilities.Loads {
			callee := load.ImportPath + "." + load.Function
			if filepath.Clean(load.Template) == filepath.Clean(route.PageFile) && !slices.Contains(loads, callee) {
				loads = append(loads, callee)
			}
		}
		var operations []string
		for _, form := range route.Capabilities.Forms {
			if form.Operation && !slices.Contains(operations, form.Handler) {
				operations = append(operations, form.Handler)
			}
		}
		fmt.Fprintf(&b, "\t\t{Path: %q", route.Path)
		if len(query) > 0 {
			fmt.Fprintf(&b, ", Query: %#v", query)
		}
		if len(operations) > 0 {
			fmt.Fprintf(&b, ", Operations: %#v", operations)
		}
		if len(loads) > 0 {
			fmt.Fprintf(&b, ", Loads: %#v", loads)
		}
		b.WriteString("},\n")
	}
	b.WriteString("\t})\n}\n")
	source, err := format.Source(b.Bytes())
	if err != nil {
		return routetree.Generated{}, false, fmt.Errorf("popcornweb: format %s: %w", PageViewsOutput, err)
	}
	return routetree.Generated{Path: filepath.Join(treeRoot, PageViewsOutput), Source: source}, true, nil
}
