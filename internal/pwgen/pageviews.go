package pwgen

import (
	"bytes"
	"fmt"
	"go/format"
	"path/filepath"
	"slices"

	"github.com/shibukawa/tinybind-go/routetree"
)

// PageViewsOutput is the file in a page tree's root that registers the tree
// for MCP Apps.
const PageViewsOutput = "views_pw_gen.go"

// PageViews writes a tree root's registration with pwruntime.RegisterPages: its
// generated RenderFragment, and each route's path with the operations its
// forms name, so a view submits only what the page's browser POST dispatches.
// Both transports' registries declare RenderFragment alike, so one file serves
// both builds.
//
// packageName is the tree root's package. It returns false for a tree with no
// page a fragment can render.
func PageViews(treeRoot, packageName string, routes []routetree.Route) (routetree.Generated, bool, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\n\npackage %s\n\n", PageGeneratedHeader, packageName)
	b.WriteString("import \"github.com/shibukawa/popcornweb/pwruntime\"\n\n")
	b.WriteString("// The tree's pages, as an MCP App shows them.\n")
	b.WriteString("func init() {\n\tpwruntime.RegisterPages(pwruntime.FragmentPages(RenderFragment, []pwruntime.PageRoute{\n")
	for _, route := range routes {
		var operations []string
		for _, form := range route.Capabilities.Forms {
			if form.Operation && !slices.Contains(operations, form.Handler) {
				operations = append(operations, form.Handler)
			}
		}
		fmt.Fprintf(&b, "\t\t{Path: %q", route.Path)
		if len(operations) > 0 {
			fmt.Fprintf(&b, ", Operations: %#v", operations)
		}
		b.WriteString("},\n")
	}
	b.WriteString("\t}))\n}\n")
	if len(routes) == 0 {
		return routetree.Generated{}, false, nil
	}
	source, err := format.Source(b.Bytes())
	if err != nil {
		return routetree.Generated{}, false, fmt.Errorf("popcornweb: format %s: %w", PageViewsOutput, err)
	}
	return routetree.Generated{Path: filepath.Join(treeRoot, PageViewsOutput), Source: source}, true, nil
}
