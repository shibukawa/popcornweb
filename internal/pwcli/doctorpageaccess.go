package pwcli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/shibukawa/popcornweb/internal/pathpattern"
	"github.com/shibukawa/popcornweb/internal/pwcheck"
	"github.com/shibukawa/popcornweb/internal/pwgen"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinybind-go/routetree"
	templatehtmlbind "github.com/shibukawa/tinybind-go/templates/htmlbind"
)

// checkPageAccess reads each page's declaration of who it is drawn for
// against the rest of the project: the top page, the 401 page's title, the
// guard's patterns, and the forms a signed-out visitor is shown. pw generate
// refuses the declarations a page cannot draw; these are what it does not.
func (r *checkRun) checkPageAccess() {
	config := r.State.config
	if len(config.Generate.Pages) == 0 {
		return
	}
	tools, err := collectPageToolAccess(r.Root, config.Generate)
	if err != nil {
		return
	}
	protection, _ := pathpattern.Compile(configList(r.Config.raw("auth.protection.include")))
	exclusion, _ := pathpattern.Compile(configList(r.Config.raw("auth.protection.exclude")))
	for _, declared := range config.Generate.Pages {
		treeRoot := filepath.Join(r.Root, filepath.FromSlash(declared))
		tree, err := routetree.Discover(pwgen.PageConfig(treeRoot, ""))
		if err != nil {
			continue
		}
		for _, route := range tree.Routes {
			access, err := readPageAccess(route.LogicFile)
			if err != nil {
				continue
			}
			where := r.relative(route.PageFile)
			if access.Declared {
				where = r.relative(route.LogicFile)
			}
			if route.Path == "/" && access.SignIn == pwruntime.SignInRequired {
				r.report(pwcheck.TopPageRequiresSignIn, "the page / declares SignIn: pw.SignInRequired", where)
			}
			if access.SignIn == pwruntime.SignInRequired && access.Title == "" {
				r.report(pwcheck.PageAccessUntitled, "the page "+route.Path+" is SignInRequired with no Title", where)
			}
			if len(protection) > 0 && pathpattern.Protected(protection, exclusion, samplePath(route.Path)) {
				r.report(pwcheck.ProtectionCoversPage,
					"auth.protection.include covers the page "+route.Path+", so a signed-out visitor is redirected before the page answers",
					"auth.protection.include")
			}
			if access.SignIn != pwruntime.SignInOptional {
				continue
			}
			for _, template := range routeTemplates(route) {
				source, err := os.ReadFile(template)
				if err != nil {
					continue
				}
				r.checkSignedOutForms(route.Path, template, source, tools)
			}
		}
	}
}

func (r *checkRun) checkSignedOutForms(path, template string, source []byte, tools map[string]pageResource) {
	forms, err := templatehtmlbind.ActionRefs(template, source,
		templatehtmlbind.WithAnalysisActionNames(templatehtmlbind.ActionNamesResolved),
		templatehtmlbind.WithAnalysisBindings(pwgen.MessageBindings()))
	if err != nil {
		return
	}
	for _, form := range forms {
		tool, ok := tools[form.Handler]
		if !ok || len(form.Guards) > 0 || (tool.Scope == "" && !tool.Authorize) {
			continue
		}
		r.report(pwcheck.OptionalPageUnguardedForm,
			"the page "+path+" shows signed-out visitors a form posting to "+tool.ID+", which needs sign-in", r.relative(template))
	}
}

// collectPageToolAccess is what the form check needs of each tool, keyed by
// its ID, which is what a form names.
func collectPageToolAccess(root string, scope generationScope) (map[string]pageResource, error) {
	tools := map[string]pageResource{}
	err := walkCapabilities(root, scope.Tools, scope, pwgen.KindTool, func(_ string, capability pwgen.Capability) {
		tools[capability.ID] = pageResource{ID: capability.ID, Scope: capability.Scope, Authorize: capability.Authorize}
	})
	return tools, err
}

// routeTemplates are the templates a route renders: its layouts and its page.
func routeTemplates(route routetree.Route) []string {
	templates := make([]string, 0, len(route.Layouts)+1)
	for _, layout := range route.Layouts {
		templates = append(templates, layout.File)
	}
	return append(templates, route.PageFile)
}

// routeParameter is one {name} or {name...} segment of a route path.
var routeParameter = regexp.MustCompile(`\{[^}]+\}`)

// samplePath is a concrete path the route serves, for matching it against
// the guard's patterns, which match paths rather than patterns.
func samplePath(path string) string {
	return routeParameter.ReplaceAllString(path, "x")
}

func (r *checkRun) relative(path string) string {
	if relative, err := filepath.Rel(r.Root, path); err == nil && !strings.HasPrefix(relative, "..") {
		return filepath.ToSlash(relative)
	}
	return path
}
