package pwcheck

// PW02xx: what the route table says about paths that collide and paths nothing
// serves.
//
// These declare the RouteTable input, which api:cli-generate writes as
// data:route-table. A runner that cannot build an input skips the checks that
// need it and reports the gap, so a project that has not generated is told the
// routes were not examined instead of being shown a clean route section
// nothing backs up.
const (
	DuplicateRoutePattern  = "PW0201"
	FrameworkMountClash    = "PW0202"
	UnresolvedRegistration = "PW0203"
	// A page's declaration of who it is drawn for (docs/design/page-access.md).
	TopPageRequiresSignIn     = "PW0204"
	PageAccessUntitled        = "PW0205"
	ProtectionCoversPage      = "PW0206"
	OptionalPageUnguardedForm = "PW0207"
)

func init() {
	register(
		Check{
			ID: DuplicateRoutePattern, Group: GroupRoutes,
			Title:    "two registrations share one route pattern",
			Severity: Error, DevSeverity: Error, Scope: Every,
			Inputs: RouteTable, Phase: Doctor,
			// net/http panics at registration, so this is a startup crash that
			// can be found without starting.
			Remedy: "remove one registration",
		},
		Check{
			ID: UnresolvedRegistration, Group: GroupRoutes,
			Title:    "a route registration the analysis could not read a pattern from",
			Severity: Note, DevSeverity: Note, Scope: Every,
			Inputs: RouteTable, Phase: Doctor,
			// The route runs; what is missing is knowing about it. Every other
			// route check is silent about that path, and the OpenAPI document
			// omits it, so the note is what keeps a clean report honest.
			Remedy: "register a literal method-and-path pattern, per rule:static-route-discovery",
		},
		Check{
			ID: FrameworkMountClash, Group: GroupRoutes,
			Title:    "an application route collides with an enabled framework mount",
			Severity: Error, DevSeverity: Error, Scope: Every,
			Inputs: RouteTable | Config, Phase: Doctor,
			Remedy: "move the route, or disable the mount with its configuration key",
		},
		Check{
			ID: TopPageRequiresSignIn, Group: GroupRoutes,
			Title:    "the top page is SignInRequired",
			Severity: Error, DevSeverity: Error, Scope: Every,
			Inputs: ProjectFiles, Phase: Doctor,
			// pw generate refuses it too. The top page is where a person and an
			// agent learn what the service is, so it always answers.
			Remedy: "make the top page SignInOptional: show what the service is and a way to sign in, and read the signed-in parts with optional loads",
		},
		Check{
			ID: PageAccessUntitled, Group: GroupRoutes,
			Title:    "a SignInRequired page has no Title",
			Severity: Warning, DevSeverity: Warning, Scope: Every,
			Inputs: ProjectFiles, Phase: Doctor,
			// The 401 page a signed-out visitor sees names the page by its Title.
			Remedy: "give the page's Access a Title, and a Description of what signing in shows",
		},
		Check{
			ID: ProtectionCoversPage, Group: GroupRoutes,
			Title:    "auth.protection.include covers a page",
			Severity: Error, DevSeverity: Error, Scope: Every,
			Inputs: ProjectFiles | Config, Phase: Doctor,
			// The guard redirects before the page's own declaration is read, so
			// the page never answers a signed-out visitor with what it is.
			Remedy: "declare the page's Access in its page.go and keep auth.protection for handlers/",
		},
		Check{
			ID: OptionalPageUnguardedForm, Group: GroupRoutes,
			Title:    "a SignInOptional page shows signed-out visitors a form that needs sign-in",
			Severity: Note, DevSeverity: Note, Scope: Every,
			Inputs: ProjectFiles, Phase: Doctor,
			// The tool refuses the post with 401, after the visitor filled it in.
			Remedy: "put the form inside {if viewer} with a sign-in link in the {else}, reading viewer with an optional load",
		},
	)
}
