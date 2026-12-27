package pwruntime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
)

// Capabilities are what an application offers to agents: Resources to read
// and Tools to change things. docs/design/mcp-first-architecture.md describes
// them.
//
// The definitions are registered by generated init code, one per file in the
// resources/ and tools/ trees. They are read by every surface that reaches
// them: the MCP endpoint, the page runtime and the browser host. So the table
// lives here, below all of those surfaces, and holds nothing specific to any
// one of them. Each surface only translates.
//
// A definition carries its schemas as JSON text and its behaviour as a
// closure over bytes. The closure is generated around the author's function,
// with tinybind's BindObject<Type> on the way in and the type's jsonbind
// encoder on the way out. So nothing here reflects over an application type.

// Annotations are a Tool's behaviour hints. They are passed to clients
// verbatim, and the browser uses the same hints to decide whether to ask the
// person first. The generated definition always sets all four, already
// resolved from the author's options, so a zero value here is a statement
// ("not destructive"), not "unspecified".
type Annotations struct {
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

// Visibility says who may see and call a Tool.
type Visibility uint8

const (
	// VisibleToModelAndApp is the default: the model can call the tool, and
	// so can an MCP Apps view.
	VisibleToModelAndApp Visibility = iota
	// VisibleToAppOnly hides the tool from the model. Only an MCP Apps view,
	// a page form or the browser host calls it. It costs nothing from a
	// client's tool budget, which is why fine-grained UI operations are
	// written this way.
	VisibleToAppOnly
)

// Tool is one operation that changes state.
type Tool struct {
	// Name is the operation ID, such as "users.retire". It is the MCP tool
	// name, and what a page's server-action names.
	Name        string
	Title       string
	Description string
	// InputSchema is a JSON Schema object for the arguments. OutputSchema is
	// the schema of the structured result, or empty when the tool has none.
	InputSchema  string
	OutputSchema string
	Annotations  Annotations
	// Scope is the OAuth scope a caller needs. Empty means none beyond what
	// the endpoint itself requires.
	Scope string
	// Authorize, when set, decides whether the caller may use the tool, on
	// every entry: tools/call, a page's form, POST /_tool/. A refusal is the
	// error it returns. It runs before the arguments are bound.
	Authorize func(ctx context.Context) error
	// Page is the page-tree path pattern an MCP App shows for the result.
	Page       string
	Visibility Visibility
	// PersonalData says the tool shows or changes the person's own data.
	PersonalData bool
	// Call runs the tool on a JSON arguments object. The returned error is
	// one of these:
	//   - nil on success
	//   - an *ArgumentError when the arguments did not bind
	//   - an error made by ToolFailure, whose message the caller may see
	//   - anything else, which is logged and never shown
	Call func(ctx context.Context, arguments []byte) (ToolOutcome, error)
}

// ToolOutcome is what a successful call produced.
type ToolOutcome struct {
	// Structured is the JSON encoding of the result, matching OutputSchema.
	// It is empty for a tool that has no OutputSchema.
	Structured []byte
	// Text is the summary written for the model. When it is empty, the
	// structured result itself is the text.
	Text string
	// Next is where a page's form goes after the call, a local path, or
	// empty for the page itself (pw.ToolResult.Next).
	Next string
}

// Resource is one thing that can be read.
type Resource struct {
	// Name is the resource ID, such as "users.get".
	Name        string
	Title       string
	Description string
	// URITemplate is relative to the application's resource base, such as
	// "users/{id}" or "users{?q,limit,cursor}". Only simple path variables
	// and one trailing form-style query block are allowed. They are the forms
	// that can be matched back unambiguously.
	URITemplate  string
	MimeType     string
	InputSchema  string
	OutputSchema string
	Scope        string
	// Public resources may be read without signing in, and their reads are
	// marked publicly cacheable.
	Public bool
	// PersonalData says the resource shows the person's own data.
	PersonalData bool
	// Authorize, when set, decides whether the caller may read the resource,
	// on every entry: resources/read, its twin tool, GET /_r/, and a page's
	// load, through LoadHook.
	Authorize func(ctx context.Context) error
	// Page is the page-tree path pattern an MCP App shows for the twin
	// tool's result.
	Page string
	// Callee is the Go function behind the resource, qualified by its import
	// path ("example.com/app/resources/users.Get"), which is how a page's
	// load names it.
	Callee string
	// Read returns the JSON encoding of the resource for a JSON arguments
	// object. The arguments were built from the URI's variables, already
	// coerced to the types InputSchema names. It reports an *ArgumentError
	// when they do not bind, and ErrResourceNotFound when nothing is there.
	Read func(ctx context.Context, arguments []byte) ([]byte, error)

	template  uriTemplate
	variables map[string]schemaKind
}

// ArgumentError wraps the binder's error, so that every surface can tell "you
// sent the wrong thing" from "the operation failed".
type ArgumentError struct{ Err error }

func (e *ArgumentError) Error() string { return "invalid arguments: " + e.Err.Error() }
func (e *ArgumentError) Unwrap() error { return e.Err }

// AuthorizationError is an operation's Authorize refusing the caller. Err is
// what Authorize returned: a Problem such as Forbidden or Unauthorized
// answers with its own status, and anything else is a 403.
type AuthorizationError struct{ Err error }

func (e *AuthorizationError) Error() string { return "not authorized: " + e.Err.Error() }
func (e *AuthorizationError) Unwrap() error { return e.Err }

// Permits reports whether an operation's Authorize admits the caller. An
// operation without one admits everybody its scope does.
func Permits(ctx context.Context, authorize func(context.Context) error) bool {
	return authorize == nil || authorize(ctx) == nil
}

// ErrResourceNotFound is what a Resource's Read returns, possibly wrapped,
// when the URI names nothing.
var ErrResourceNotFound = errors.New("resource not found")

// ToolFailure is an error whose message is meant for the caller: "that user
// is already retired". A tool returns it for an outcome the model or the
// person should read and react to. Every other error is logged and replaced
// by a fixed message, because its text may name a table, a path or a secret.
func ToolFailure(message string) error { return &toolFailure{message} }

type toolFailure struct{ message string }

func (e *toolFailure) Error() string { return e.message }

// ToolFailureMessage returns the caller-facing message of an error made by
// ToolFailure, and whether there was one.
func ToolFailureMessage(err error) (string, bool) {
	var failure *toolFailure
	if errors.As(err, &failure) {
		return failure.message, true
	}
	return "", false
}

// CapabilitySet is a table of Tools and Resources. The application has one,
// filled by generated init. A test builds its own.
//
// Registration happens before serving. Readers load a frozen snapshot, the
// same arrangement as the page action table, so a lookup never takes a lock.
type CapabilitySet struct {
	mu       sync.Mutex
	snapshot atomic.Pointer[capabilitySnapshot]
}

type capabilitySnapshot struct {
	tools     []Tool
	toolIndex map[string]int
	resources []Resource
	skills    []Skill
}

// RegisterTool adds a Tool. A definition that breaks the rules above is a
// generator bug, not a runtime condition, so it panics at init and names what
// was wrong. A second Tool with the same name replaces the first, because
// regenerating is what produces the second call.
func (s *CapabilitySet) RegisterTool(tool Tool) {
	if err := validateTool(tool); err != nil {
		panic("pwruntime: " + err.Error())
	}
	if authorize, call := tool.Authorize, tool.Call; authorize != nil {
		// Here rather than at each entry, so an entry added later cannot
		// forget it.
		tool.Call = func(ctx context.Context, arguments []byte) (ToolOutcome, error) {
			if err := authorize(ctx); err != nil {
				return ToolOutcome{}, &AuthorizationError{Err: err}
			}
			return call(ctx, arguments)
		}
	}
	s.update(func(next *capabilitySnapshot) {
		if i, ok := next.toolIndex[tool.Name]; ok {
			next.tools[i] = tool
			return
		}
		next.tools = append(next.tools, tool)
		sort.Slice(next.tools, func(i, j int) bool { return next.tools[i].Name < next.tools[j].Name })
	})
}

// RegisterResource adds a Resource. The same rules as RegisterTool apply. Its
// URI template must parse, and every variable in it must be a property of its
// input schema.
func (s *CapabilitySet) RegisterResource(resource Resource) {
	if err := prepareResource(&resource); err != nil {
		panic("pwruntime: " + err.Error())
	}
	if authorize, read := resource.Authorize, resource.Read; authorize != nil {
		resource.Read = func(ctx context.Context, arguments []byte) ([]byte, error) {
			if err := authorize(ctx); err != nil {
				return nil, &AuthorizationError{Err: err}
			}
			return read(ctx, arguments)
		}
	}
	s.update(func(next *capabilitySnapshot) {
		for i := range next.resources {
			if next.resources[i].Name == resource.Name {
				next.resources[i] = resource
				return
			}
		}
		next.resources = append(next.resources, resource)
		// The most specific template is tried first. That is the one with
		// the most literal text, so "users/me" wins over "users/{id}" for the
		// URI they could both match. Ties fall back to the name, so the order
		// does not depend on init order.
		sort.SliceStable(next.resources, func(i, j int) bool {
			a, b := next.resources[i].template.literalLength(), next.resources[j].template.literalLength()
			if a != b {
				return a > b
			}
			return next.resources[i].Name < next.resources[j].Name
		})
	})
}

func (s *CapabilitySet) update(change func(*capabilitySnapshot)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := &capabilitySnapshot{toolIndex: map[string]int{}}
	if current := s.snapshot.Load(); current != nil {
		next.tools = append([]Tool(nil), current.tools...)
		next.resources = append([]Resource(nil), current.resources...)
		next.skills = append([]Skill(nil), current.skills...)
	}
	reindex := func() {
		clear(next.toolIndex)
		for i, tool := range next.tools {
			next.toolIndex[tool.Name] = i
		}
	}
	// The index is current before the change, so that a change can find what
	// it replaces, and is rebuilt after it, because a change may reorder.
	reindex()
	change(next)
	reindex()
	s.snapshot.Store(next)
}

func (s *CapabilitySet) load() *capabilitySnapshot {
	if snapshot := s.snapshot.Load(); snapshot != nil {
		return snapshot
	}
	return &capabilitySnapshot{}
}

// Tools returns every Tool, sorted by name. The slice is shared and must not
// be modified.
func (s *CapabilitySet) Tools() []Tool { return s.load().tools }

// Tool returns the Tool with this name.
func (s *CapabilitySet) Tool(name string) (Tool, bool) {
	snapshot := s.load()
	i, ok := snapshot.toolIndex[name]
	if !ok {
		return Tool{}, false
	}
	return snapshot.tools[i], true
}

// Resources returns every Resource, most specific template first. The slice
// is shared and must not be modified.
func (s *CapabilitySet) Resources() []Resource { return s.load().resources }

// MatchResource finds the Resource whose template matches a relative URI
// (the part after the resource base). It returns the arguments object built
// from the URI's variables.
func (s *CapabilitySet) MatchResource(relative string) (Resource, []byte, error) {
	for _, resource := range s.load().resources {
		values, matched, err := resource.template.match(relative)
		if !matched {
			continue
		}
		if err != nil {
			return resource, nil, err
		}
		arguments, err := buildArguments(values, resource.variables)
		if err != nil {
			return resource, nil, err
		}
		return resource, arguments, nil
	}
	return Resource{}, nil, ErrResourceNotFound
}

// Reset clears the set, for a test that registers its own.
func (s *CapabilitySet) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Store(nil)
}

// DefaultCapabilities is the application's table, which generated init
// fills.
var DefaultCapabilities = &CapabilitySet{}

// RegisterTool adds a Tool to the application's table.
func RegisterTool(tool Tool) { DefaultCapabilities.RegisterTool(tool) }

// RegisterResource adds a Resource to the application's table.
func RegisterResource(resource Resource) { DefaultCapabilities.RegisterResource(resource) }

func validateTool(tool Tool) error {
	if err := validateCapabilityName(tool.Name); err != nil {
		return fmt.Errorf("tool %q: %w", tool.Name, err)
	}
	if tool.Call == nil {
		return fmt.Errorf("tool %q: no Call", tool.Name)
	}
	if _, err := parseObjectSchema(tool.InputSchema); err != nil {
		return fmt.Errorf("tool %q: input schema: %w", tool.Name, err)
	}
	if tool.Annotations.ReadOnly && tool.Annotations.Destructive {
		return fmt.Errorf("tool %q: read-only and destructive at once", tool.Name)
	}
	return nil
}

func prepareResource(resource *Resource) error {
	if err := validateCapabilityName(resource.Name); err != nil {
		return fmt.Errorf("resource %q: %w", resource.Name, err)
	}
	if resource.Read == nil {
		return fmt.Errorf("resource %q: no Read", resource.Name)
	}
	template, err := parseURITemplate(resource.URITemplate)
	if err != nil {
		return fmt.Errorf("resource %q: %w", resource.Name, err)
	}
	properties, err := parseObjectSchema(resource.InputSchema)
	if err != nil {
		return fmt.Errorf("resource %q: input schema: %w", resource.Name, err)
	}
	variables := make(map[string]schemaKind, len(template.variables()))
	for _, name := range template.variables() {
		kind, ok := properties[name]
		if !ok {
			return fmt.Errorf("resource %q: template variable {%s} is not a property of the input schema", resource.Name, name)
		}
		if kind.base == kindObject || kind.base == kindUnknown {
			return fmt.Errorf("resource %q: template variable {%s} must be a scalar or an array of scalars", resource.Name, name)
		}
		variables[name] = kind
	}
	if resource.MimeType == "" {
		resource.MimeType = "application/json"
	}
	resource.template = template
	resource.variables = variables
	return nil
}

// validateCapabilityName applies the MCP tool-name rules to every capability:
// 1 to 128 characters from A-Z, a-z, 0-9, '_', '-' and '.'. Resources follow
// them too, so one name works on every surface.
func validateCapabilityName(name string) error {
	if name == "" || len(name) > 128 {
		return errors.New("a name must be 1 to 128 characters")
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return fmt.Errorf("a name may not contain %q", r)
		}
	}
	return nil
}

// ResourceByCallee returns the resource whose Go function is callee.
func (s *CapabilitySet) ResourceByCallee(callee string) (Resource, bool) {
	for _, resource := range s.load().resources {
		if resource.Callee != "" && resource.Callee == callee {
			return resource, true
		}
	}
	return Resource{}, false
}

// AuthorizeLoad is the template load hook every render installs: a page's
// load calls a resource's Go function directly rather than through this
// table, so the resource's scope and Authorize are checked here before it, by
// the rule every entry shares (HoldsScope). A person's session holds every
// scope, so a browser render is held only to Authorize; a page drawn for an
// MCP App under a bearer token is held to the token's scopes too. A load of a
// function that is not a registered resource is not checked.
func AuthorizeLoad(ctx context.Context, callee string) error {
	return DefaultCapabilities.AuthorizeLoad(ctx, callee)
}

// AuthorizeLoad is the package function's work, against this set.
func (s *CapabilitySet) AuthorizeLoad(ctx context.Context, callee string) error {
	resource, ok := s.ResourceByCallee(callee)
	if !ok {
		return nil
	}
	if !HoldsScope(ctx, resource.Scope) {
		if !RequestAuthentication(ctx).Authenticated {
			return Unauthorized()
		}
		return &AuthorizationError{Err: Forbidden(Problem{Code: "insufficient_scope", Message: "the token lacks the scope " + resource.Scope})}
	}
	if resource.Authorize == nil {
		return nil
	}
	if err := resource.Authorize(ctx); err != nil {
		return &AuthorizationError{Err: err}
	}
	return nil
}
