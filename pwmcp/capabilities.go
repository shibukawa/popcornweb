package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/shibukawa/popcornweb/contrib/otel"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// UIExtension is the MCP Apps extension identifier. A client that declares it
// on a request is an MCP Apps host, and only such a client is shown the tools
// meant for views.
const UIExtension = "io.modelcontextprotocol/ui"

// MountOptions configures how a CapabilitySet is served.
type MountOptions struct {
	// ResourceBase is the absolute URI that every resource URI is relative
	// to, such as "https://app.example.com/_r/". It is required, because a
	// resource URI is only meaningful as an absolute one.
	ResourceBase string
	// InquiryBase is the absolute URL of the confirmation pages, such as
	// "https://app.example.com/_inquiry/". A question a client cannot answer
	// in its reply names its page there for the person to open.
	InquiryBase string
	// Authorize reports whether the caller of this request holds a scope. An
	// empty scope is always allowed. A nil Authorize allows everything, which
	// is the development arrangement until the resource server is built
	// (milestone M2).
	//
	// A capability the caller may not use is not listed, and calling it is
	// answered as if it did not exist. Admitting that it exists would tell an
	// unauthorized caller what the application can do.
	Authorize func(ctx context.Context, scope string) bool
	// Bundle shares one tool among a group's operations of one risk tier
	// (pwruntime.ExposeTools). It is server.mcp_bundle's "tier", the default.
	// False exposes every operation as its own tool.
	Bundle bool
	// StepUp answers a call to an operation the caller holds no scope for
	// with 403 insufficient_scope, naming the scope it needs, instead of as if
	// it did not exist. A protected endpoint sets it, because its callers are
	// authenticated and the spec's step-up flow needs the scope's name. An
	// unprotected endpoint leaves it off and reveals nothing.
	StepUp bool
	// Challenge, when set, makes the endpoint answer callers that have not
	// signed in: what they may use runs, what needs sign-in is still listed,
	// and calling it is answered with the error Challenge returns, a 401 that
	// tells the host to sign the person in and repeat the call. The scope is
	// the one the operation needs, or empty.
	Challenge func(scope string) *Error
	// Pages draws the site's pages for MCP Apps. With it, a tool whose
	// options name a Page shows that page in a host, and the view and the page
	// tools are served. Nil shows no pages until Endpoint.SetPageRenderer
	// installs one.
	Pages pwruntime.PageRenderer
}

// Mount routes tools/list, tools/call, resources/list,
// resources/templates/list and resources/read to the set, and adds tools and
// resources to what server/discover advertises.
//
// Every Resource is also offered as a read-only tool of the same name, its
// twin. A model calls tools and never reads resources itself, so without the
// twin nothing a model can do would reach the application's data.
//
// Which operations share a tool is decided here, once, from the whole set.
// A request then only filters out the members its caller may not use, so a
// tool's name does not change with the caller's scopes.
//
// The results are read through the caller's authorization, so they carry
// cacheScope "private" and a TTL of zero. A public resource read is the one
// exception, marked "public".
//
// Mount panics on a set where one tool name would mean two things, such as a
// tool named like a bundle. That is a naming mistake in the application, and
// NewEndpoint reports it as a startup error first.
func Mount(server *Server, set *pwruntime.CapabilitySet, options MountOptions) {
	mount(server, set, options)
}

func mount(server *Server, set *pwruntime.CapabilitySet, options MountOptions) *mounted {
	if options.ResourceBase == "" {
		panic("pwmcp: Mount needs a ResourceBase")
	}
	if message, conflict := pwruntime.ExposureConflict(set); conflict {
		panic("pwmcp: " + message)
	}
	m := &mounted{set: set, options: options, logger: server, operations: map[string]*operation{}}
	var refs []pwruntime.OperationRef
	for _, resource := range set.Resources() {
		m.operations[resource.Name] = twinOperation(resource)
		refs = append(refs, pwruntime.ResourceTwinRef(resource))
	}
	for _, tool := range set.Tools() {
		m.operations[tool.Name] = toolOperation(tool)
		refs = append(refs, pwruntime.ToolRef(tool))
	}
	m.exposed = pwruntime.ExposeTools(refs, options.Bundle)
	m.mountPages(server.info)
	m.exposedByName = make(map[string]pwruntime.ExposedTool, len(m.exposed))
	for _, exposed := range m.exposed {
		m.exposedByName[exposed.Name] = exposed
	}
	server.Route(MethodToolsList, m.listTools)
	server.Route(MethodToolsCall, m.callTool)
	server.Route(MethodResourcesList, m.listResources)
	server.Route(MethodResourceTemplatesList, m.listResourceTemplates)
	server.Route(MethodResourcesRead, m.readResource)
	m.mountSkills(server)
	if server.capabilities.Tools == nil {
		server.capabilities.Tools = &ToolsCapability{}
	}
	if server.capabilities.Resources == nil {
		server.capabilities.Resources = &ResourcesCapability{}
	}
	return m
}

type mounted struct {
	set     *pwruntime.CapabilitySet
	options MountOptions
	logger  *Server

	operations    map[string]*operation
	exposed       []pwruntime.ExposedTool
	exposedByName map[string]pwruntime.ExposedTool

	// pages is what the page tools need; its renderer is nil until the
	// site's pages are served.
	pages pageState
}

// operation is one Tool or one Resource's twin, as a tool caller reaches it.
type operation struct {
	name        string
	title       string
	description string
	inputSchema string
	// outputSchema is empty for a tool that has none.
	outputSchema string
	annotations  pwruntime.Annotations
	scope        string
	// authorize is the operation's own Authorize, or nil.
	authorize func(ctx context.Context) error
	appOnly   bool
	// page is the operation's Page pattern, or empty.
	page string
	// callee is a Resource twin's Go function, qualified by import path, by
	// which the page that loads it is found when it names no Page.
	callee string
	// showsPage is set on the page tools, whose result is always a page.
	showsPage bool
	run       func(ctx context.Context, arguments []byte) (pwruntime.ToolOutcome, error)
	// def is the input schema as a bundle embeds it: with an $id, so that its
	// own #/$defs references keep resolving inside the bundle's schema.
	def json.RawMessage
}

func toolOperation(tool pwruntime.Tool) *operation {
	return withDef(&operation{
		name: tool.Name, title: tool.Title, description: tool.Description,
		inputSchema: tool.InputSchema, outputSchema: tool.OutputSchema,
		annotations: tool.Annotations, scope: tool.Scope, authorize: tool.Authorize,
		appOnly: tool.Visibility == pwruntime.VisibleToAppOnly,
		page:    tool.Page,
		run: func(ctx context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			// A Personal Agent Protocol caller may first have to approve it.
			return pwruntime.RunWithApproval(ctx, tool, arguments, func() (pwruntime.ToolOutcome, error) {
				return tool.Call(ctx, arguments)
			})
		},
	})
}

// twinNotFound is what a twin tool reports for a Resource that is not there.
// It is a tool result the model reads, not an error it cannot.
const twinNotFound = "nothing was found for these arguments"

func twinOperation(resource pwruntime.Resource) *operation {
	return withDef(&operation{
		name: resource.Name, title: resource.Title, description: resource.Description,
		inputSchema: resource.InputSchema, outputSchema: resource.OutputSchema,
		// Reading changes nothing, may be repeated, and stays inside this
		// application.
		annotations: pwruntime.Annotations{ReadOnly: true, Idempotent: true},
		scope:       resource.Scope,
		authorize:   resource.Authorize,
		page:        resource.Page,
		callee:      resource.Callee,
		run: func(ctx context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			data, err := resource.Read(ctx, arguments)
			if errors.Is(err, pwruntime.ErrResourceNotFound) {
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure(twinNotFound)
			}
			if err != nil {
				return pwruntime.ToolOutcome{}, err
			}
			return pwruntime.ToolOutcome{Structured: data}, nil
		},
	})
}

func withDef(op *operation) *operation {
	var schema map[string]json.RawMessage
	if json.Unmarshal([]byte(op.inputSchema), &schema) == nil && schema != nil {
		delete(schema, "$schema")
		id, _ := json.Marshal("urn:popcornweb:operation:" + op.name)
		schema["$id"] = id
		op.def, _ = json.Marshal(schema)
	}
	if op.def == nil {
		op.def = json.RawMessage(op.inputSchema)
	}
	return op
}

// permitted is allowed plus the operation's own Authorize.
func (m *mounted) permitted(ctx context.Context, op *operation) bool {
	return m.allowed(ctx, op.scope) && pwruntime.Permits(ctx, op.authorize)
}

// listable is what a caller is shown: what it may use, and, on an endpoint
// that answers anonymous callers, what signing in would let it use, so that a
// model can call it and the call can ask for sign-in.
func (m *mounted) listable(ctx context.Context, scope string, authorize func(context.Context) error) bool {
	if m.allowed(ctx, scope) && pwruntime.Permits(ctx, authorize) {
		return true
	}
	return m.signInLifts(ctx, scope, authorize)
}

// signInLifts reports whether signing in may let this caller use an
// operation it is refused now.
func (m *mounted) signInLifts(ctx context.Context, scope string, authorize func(context.Context) error) bool {
	if m.options.Challenge == nil || pwruntime.IdentityOf(ctx) == pwruntime.IdentityAccount {
		return false
	}
	_, lifts := pwruntime.SignInLifts(pwruntime.CheckAccess(ctx, scope, authorize))
	return lifts
}

// securitySchemes is the hint ChatGPT reads per tool: noauth for what anyone
// may call, oauth2 with the scope for what needs sign-in. It is judged for a
// caller with no account, whoever is asking, since it describes the tool.
func (m *mounted) securitySchemes(ctx context.Context, ops ...*operation) []map[string]any {
	if m.options.Challenge == nil {
		return nil
	}
	anonymous := pwruntime.WithAuthentication(ctx, pwruntime.Authentication{})
	open, scopes, signIn := false, []string{}, false
	for _, op := range ops {
		if _, lifts := pwruntime.SignInLifts(pwruntime.CheckAccess(anonymous, op.scope, op.authorize)); lifts {
			signIn = true
			if op.scope != "" && !slices.Contains(scopes, op.scope) {
				scopes = append(scopes, op.scope)
			}
		} else {
			open = true
		}
	}
	var schemes []map[string]any
	if open {
		schemes = append(schemes, map[string]any{"type": "noauth"})
	}
	if signIn {
		schemes = append(schemes, map[string]any{"type": "oauth2", "scopes": scopes})
	}
	return schemes
}

// withSecuritySchemes puts the hint on a listed tool, at the top level and
// mirrored in _meta, where clients that read only _meta look.
func withSecuritySchemes(entry wireTool, schemes []map[string]any) wireTool {
	if len(schemes) == 0 {
		return entry
	}
	entry.SecuritySchemes = schemes
	meta := map[string]any{}
	if len(entry.Meta) > 0 {
		_ = json.Unmarshal(entry.Meta, &meta)
	}
	meta["securitySchemes"] = schemes
	entry.Meta, _ = json.Marshal(meta)
	return entry
}

// refusal is the answer to a caller refused an operation: on an endpoint that
// answers anonymous callers, a caller with no account is challenged to sign
// in; otherwise as refuseScope says.
func (m *mounted) refusal(ctx context.Context, scope, name string) *Error {
	if m.options.Challenge != nil && pwruntime.IdentityOf(ctx) != pwruntime.IdentityAccount {
		return m.options.Challenge(scope)
	}
	return m.refuseScope(scope, name)
}

func (m *mounted) allowed(ctx context.Context, scope string) bool {
	return scope == "" || m.options.Authorize == nil || m.options.Authorize(ctx, scope)
}

// isHost reports whether this request's client declared the MCP Apps
// extension. Only such a client is shown the operations meant for views.
func isHost(call *Call) bool {
	_, ok := call.Meta.ClientCapabilities.Extension(UIExtension)
	return ok
}

// members returns the operations of an exposed tool that this caller may use,
// or may after signing in (listable).
func (m *mounted) members(ctx context.Context, exposed pwruntime.ExposedTool) []*operation {
	var visible []*operation
	for _, name := range exposed.Members {
		if op := m.operations[name]; m.listable(ctx, op.scope, op.authorize) {
			visible = append(visible, op)
		}
	}
	return visible
}

// noCursor refuses a cursor. This server never issues one, because the whole
// list fits one answer at the budget the design keeps (about 30 tools). So any
// cursor a client sends is one it made up.
func noCursor(call *Call) error {
	var params struct {
		Cursor *string `json:"cursor"`
	}
	if err := call.DecodeParams(&params); err != nil {
		return err
	}
	if params.Cursor != nil {
		return InvalidParams("unknown cursor")
	}
	return nil
}

type wireAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

func annotationsOf(a pwruntime.Annotations) wireAnnotations {
	return wireAnnotations{ReadOnlyHint: a.ReadOnly, DestructiveHint: a.Destructive, IdempotentHint: a.Idempotent, OpenWorldHint: a.OpenWorld}
}

type wireTool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Annotations  wireAnnotations `json:"annotations"`
	// SecuritySchemes says whether the tool needs sign-in (ChatGPT's
	// per-tool hint), on an endpoint that answers anonymous callers.
	SecuritySchemes []map[string]any `json:"securitySchemes,omitempty"`
	Meta            json.RawMessage  `json:"_meta,omitempty"`
}

func (op *operation) wire(meta json.RawMessage) wireTool {
	entry := wireTool{
		Name: op.name, Title: op.title, Description: op.description,
		InputSchema: json.RawMessage(op.inputSchema), Annotations: annotationsOf(op.annotations),
	}
	if op.outputSchema != "" {
		entry.OutputSchema = json.RawMessage(op.outputSchema)
	}
	entry.Meta = meta
	return entry
}

// bundleWire describes a bundle: its members' names in an action enum, and
// each member's arguments as one branch of a oneOf keyed on that action.
func bundleWire(exposed pwruntime.ExposedTool, members []*operation) wireTool {
	actions := make([]string, len(members))
	var lines []string
	defs := map[string]json.RawMessage{}
	branches := make([]json.RawMessage, len(members))
	annotations := pwruntime.Annotations{
		ReadOnly: exposed.Tier == pwruntime.TierRead, Destructive: exposed.Tier == pwruntime.TierDanger,
		Idempotent: true,
	}
	for i, op := range members {
		action := actionOf(op.name)
		actions[i] = action
		summary, _, _ := strings.Cut(op.description, "\n")
		lines = append(lines, "- "+action+": "+summary)
		defs[action] = op.def
		actionJSON, _ := json.Marshal(action)
		branches[i] = json.RawMessage(`{"properties":{"action":{"const":` + string(actionJSON) +
			`},"args":{"$ref":"#/$defs/` + action + `"}}}`)
		annotations.Idempotent = annotations.Idempotent && op.annotations.Idempotent
		annotations.OpenWorld = annotations.OpenWorld || op.annotations.OpenWorld
	}
	schema, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": actions, "description": "The operation to run."},
			"args":   map[string]any{"type": "object", "description": "The chosen operation's arguments."},
		},
		"required": []string{"action"},
		"oneOf":    branches,
		"$defs":    defs,
	})
	return wireTool{
		Name:        exposed.Name,
		Description: "Choose one operation with action, and pass its arguments in args:\n" + strings.Join(lines, "\n"),
		InputSchema: schema,
		Annotations: annotationsOf(annotations),
	}
}

// actionOf is an operation's name inside its bundle: the last segment of its
// ID, since every member shares the rest.
func actionOf(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return name
}

func (m *mounted) listTools(ctx context.Context, call *Call) (json.RawMessage, error) {
	if err := noCursor(call); err != nil {
		return nil, err
	}
	tools := []wireTool{}
	listed := map[string]bool{}
	host := isHost(call)
	for _, exposed := range m.exposed {
		members := m.members(ctx, exposed)
		if len(members) == 0 {
			continue
		}
		if exposed.Bundled() {
			entry := bundleWire(exposed, members)
			entry.Meta = m.bundleMeta(exposed.Name, members, host)
			tools = append(tools, withSecuritySchemes(entry, m.securitySchemes(ctx, members...)))
		} else {
			tools = append(tools, withSecuritySchemes(members[0].wire(m.toolMeta(members[0], host, false)), m.securitySchemes(ctx, members[0])))
		}
		if !exposed.Bundled() {
			listed[exposed.Name] = true
		}
	}
	// A host is also shown, as app-only tools, every operation a view may
	// call by name: those marked AppOnly, and each member of a bundle. A view
	// calls an operation directly, with its own schema, and these cost the
	// model nothing, because the host keeps them out of its tool list.
	if host {
		for _, name := range sortedOperationNames(m.operations) {
			op := m.operations[name]
			if listed[name] || !m.listable(ctx, op.scope, op.authorize) || (op.showsPage && m.renderer() == nil) {
				continue
			}
			tools = append(tools, op.wire(m.toolMeta(op, host, true)))
		}
	}
	return json.Marshal(struct {
		Tools      []wireTool `json:"tools"`
		TTLMs      int64      `json:"ttlMs"`
		CacheScope CacheScope `json:"cacheScope"`
	}{tools, 0, CachePrivate})
}

func sortedOperationNames(operations map[string]*operation) []string {
	names := make([]string, 0, len(operations))
	for name := range operations {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content           []textContent   `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
	TTLMs             int64           `json:"ttlMs"`
	CacheScope        CacheScope      `json:"cacheScope"`
	// Meta carries the page an MCP App shows (MetaPagePath, MetaPageHTML),
	// which a host passes to its view and keeps from the model.
	Meta json.RawMessage `json:"_meta,omitempty"`
}

// toolFailedMessage is what a caller is told about a failure the tool did not
// describe for it. The cause is in the server's log.
const toolFailedMessage = "the tool failed; the cause has been logged"

func (m *mounted) callTool(ctx context.Context, call *Call) (json.RawMessage, error) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		// A retry of a call that asked the person (MRTR) carries their
		// answers and the state the earlier reply named.
		InputResponses map[string]struct {
			Action string `json:"action"`
		} `json:"inputResponses"`
		RequestState string `json:"requestState"`
	}
	if err := call.DecodeParams(&params); err != nil {
		return nil, err
	}
	ctx = withHost(ctx, isHost(call))
	responses := make(map[string]string, len(params.InputResponses))
	for key, response := range params.InputResponses {
		responses[key] = response.Action
	}
	// A 2025 client has no MRTR, so only the confirmation page reaches its
	// person, whatever elicitation it declared at initialize.
	inline := call.Meta.ClientCapabilities.ElicitsForm() && !slices.Contains(legacyVersions, call.Meta.ProtocolVersion)
	ctx = pwruntime.WithInquiry(ctx, pwruntime.InquiryInput{
		State: params.RequestState, Responses: responses, Via: pwruntime.InquiryViaElicitation, Form: inline,
	})
	if approval, ok := approvalFromMeta(call.Params); ok {
		ctx = pwruntime.WithApproval(ctx, approval)
	}
	arguments := params.Arguments
	if len(arguments) == 0 || string(arguments) == "null" {
		arguments = json.RawMessage("{}")
	}

	if exposed, ok := m.exposedByName[params.Name]; ok {
		members := m.members(ctx, exposed)
		if len(members) == 0 {
			// Nothing here this caller may use even after signing in, which
			// is what members includes: refused as before, not challenged.
			return nil, m.refuseScope(m.operations[exposed.Members[0]].scope, params.Name)
		}
		if !exposed.Bundled() {
			return m.run(ctx, members[0], arguments)
		}
		result, err := m.runBundled(ctx, exposed, members, arguments)
		if err == nil && isToolError(result) {
			markToolError(ctx, firstText(result))
		}
		return result, err
	}
	// An operation by its own name, which only a host's view uses: an
	// app-only operation, or a member of a bundle.
	if op, ok := m.operations[params.Name]; ok && isHost(call) && !(op.showsPage && m.renderer() == nil) {
		if !m.allowed(ctx, op.scope) {
			return nil, m.refusal(ctx, op.scope, params.Name)
		}
		if !pwruntime.Permits(ctx, op.authorize) {
			if m.signInLifts(ctx, op.scope, op.authorize) {
				return nil, m.options.Challenge(op.scope)
			}
			return nil, InvalidParams("unknown tool: " + params.Name)
		}
		return m.run(ctx, op, arguments)
	}
	return nil, InvalidParams("unknown tool: " + params.Name)
}

func (m *mounted) runBundled(ctx context.Context, exposed pwruntime.ExposedTool, members []*operation, arguments json.RawMessage) (json.RawMessage, error) {
	if !isObject(arguments) {
		return toolError("arguments must be an object")
	}
	var chosen struct {
		Action string          `json:"action"`
		Args   json.RawMessage `json:"args"`
	}
	_ = json.Unmarshal(arguments, &chosen)
	if m.options.StepUp {
		for _, name := range exposed.Members {
			if op := m.operations[name]; actionOf(name) == chosen.Action && !m.allowed(ctx, op.scope) {
				return nil, m.refusal(ctx, op.scope, exposed.Name)
			}
		}
	}
	names := make([]string, len(members))
	for i, op := range members {
		names[i] = actionOf(op.name)
		if names[i] != chosen.Action {
			continue
		}
		args := chosen.Args
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		result, err := m.run(ctx, op, args)
		if err == nil && isArgumentError(result) {
			// The model can only correct a call it can see the shape of, so the
			// error carries the chosen action's schema.
			return toolError(firstText(result) + ". " + chosen.Action + " takes args matching: " + op.inputSchema)
		}
		return result, err
	}
	return toolError("action must be one of: " + strings.Join(names, ", "))
}

// argumentErrorPrefix starts the message of a call whose arguments did not
// bind, which is what pwruntime.ArgumentError writes.
const argumentErrorPrefix = "invalid arguments: "

func isArgumentError(result json.RawMessage) bool {
	var r callToolResult
	return json.Unmarshal(result, &r) == nil && r.IsError && strings.HasPrefix(firstText(result), argumentErrorPrefix)
}

func firstText(result json.RawMessage) string {
	var r callToolResult
	if json.Unmarshal(result, &r) != nil || len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].Text
}

func (m *mounted) run(ctx context.Context, op *operation, arguments json.RawMessage) (json.RawMessage, error) {
	// The scope is checked here, at the one place every call runs through:
	// a listing may show what signing in would allow, so being listed is not
	// being allowed. Authorize runs inside the operation itself.
	if !m.allowed(ctx, op.scope) {
		return nil, m.refusal(ctx, op.scope, op.name)
	}
	setSpanAttributes(ctx, otel.String(attributeOperation, op.name))
	result, err := m.runOperation(ctx, op, arguments)
	if err == nil && isToolError(result) {
		markToolError(ctx, firstText(result))
	}
	return result, err
}

func isToolError(result json.RawMessage) bool {
	var r callToolResult
	return json.Unmarshal(result, &r) == nil && r.IsError
}

func (m *mounted) runOperation(ctx context.Context, op *operation, arguments json.RawMessage) (json.RawMessage, error) {
	if !isObject(arguments) {
		return toolError("arguments must be an object")
	}
	outcome, err := op.run(ctx, arguments)
	if err != nil {
		var argumentErr *pwruntime.ArgumentError
		var form *formProblem
		var approval *pwruntime.ApprovalRequiredError
		var extension *pwruntime.ExtensionRequiredError
		switch {
		case errors.As(err, &form):
			return m.formProblemResult(ctx, op, form)
		case errors.As(err, new(*pwruntime.InquiryPendingError)):
			var pending *pwruntime.InquiryPendingError
			errors.As(err, &pending)
			return m.inquiryResult(ctx, pending.Inquiry)
		case errors.As(err, &approval):
			return approvalRequiredResult(approval.Operation)
		case errors.As(err, &extension):
			structured, _ := json.Marshal(map[string]string{"error": "extension_required", "extension": extension.Extension})
			return json.Marshal(callToolResult{Content: []textContent{{"text", "This needs the " + extension.Extension + " extension of the Personal Agent Protocol."}},
				StructuredContent: structured, IsError: true, CacheScope: CachePrivate})
		case errors.Is(err, pwruntime.ErrOperationInProgress):
			return nil, &Error{Code: CodeInternalError, Message: "the operation is being performed; repeat the call shortly", Status: 503}
		case errors.As(err, new(*pwruntime.AuthorizationError)):
			// Refused by the operation's Authorize. A caller with no account
			// that signing in may admit is challenged, where the endpoint
			// answers anonymous callers; anyone else is told only that it may
			// not, as the listing hid the operation from it.
			if scope, lifts := pwruntime.SignInLifts(err); lifts && m.options.Challenge != nil {
				return nil, m.options.Challenge(scope)
			}
			return toolError("you may not use " + op.name)
		case errors.As(err, &argumentErr):
			// An argument the model got wrong is a tool error. The spec keeps
			// it out of JSON-RPC errors, so that the model sees it and can
			// correct the call.
			return toolError(argumentErr.Error())
		default:
			if message, ok := pwruntime.ToolFailureMessage(err); ok {
				return toolError(message)
			}
			m.logger.logger.ErrorContext(ctx, "mcp tool failed", "tool", op.name, "error", err)
			return toolError(toolFailedMessage)
		}
	}
	if op.outputSchema != "" && len(outcome.Structured) == 0 {
		m.logger.logger.ErrorContext(ctx, "mcp tool declared an output schema but returned no structured result", "tool", op.name)
		return toolError(toolFailedMessage)
	}
	// Text defaults to the structured result itself. The spec asks for the
	// JSON in a text block too, for clients that ignore structuredContent.
	text := outcome.Text
	if text == "" {
		text = string(outcome.Structured)
	}
	var meta json.RawMessage
	failed := ""
	if hostFrom(ctx) {
		if path := pagePath(op, outcome, arguments); path != "" {
			meta, failed, err = m.showPage(ctx, op, path)
			if err != nil {
				return nil, err
			}
		}
	}
	if failed != "" {
		// A page tool's page failed. The view still gets the site's error
		// page, when there is one, and the text says what went wrong.
		return json.Marshal(callToolResult{
			Content: []textContent{{"text", failed}}, IsError: true,
			CacheScope: CachePrivate, Meta: meta,
		})
	}
	return json.Marshal(callToolResult{
		Content:           []textContent{{"text", text}},
		StructuredContent: outcome.Structured,
		TTLMs:             0,
		CacheScope:        CachePrivate,
		Meta:              meta,
	})
}

func toolError(message string) (json.RawMessage, error) {
	return json.Marshal(callToolResult{
		Content:    []textContent{{"text", message}},
		IsError:    true,
		CacheScope: CachePrivate,
	})
}

type wireResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type wireResourceTemplate struct {
	URITemplate string `json:"uriTemplate"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// listResources names the resources that need no values: templates without
// path variables. Every other resource is a template, listed by
// resources/templates/list.
func (m *mounted) listResources(ctx context.Context, call *Call) (json.RawMessage, error) {
	if err := noCursor(call); err != nil {
		return nil, err
	}
	resources := []wireResource{}
	if m.renderer() != nil && isHost(call) {
		resources = append(resources, wireResource{
			URI: m.pages.viewURI, Name: "popcornweb.view", Title: "Pages",
			Description: "The view that shows this site's pages.", MimeType: AppMIMEType,
		})
	}
	for _, resource := range m.set.Resources() {
		uri, concrete := resource.ConcreteURI()
		if !concrete || !m.listable(ctx, resource.Scope, resource.Authorize) {
			continue
		}
		resources = append(resources, wireResource{
			URI: m.options.ResourceBase + uri, Name: resource.Name,
			Title: resource.Title, Description: resource.Description, MimeType: resource.MimeType,
		})
	}
	return json.Marshal(struct {
		Resources  []wireResource `json:"resources"`
		TTLMs      int64          `json:"ttlMs"`
		CacheScope CacheScope     `json:"cacheScope"`
	}{resources, 0, CachePrivate})
}

func (m *mounted) listResourceTemplates(ctx context.Context, call *Call) (json.RawMessage, error) {
	if err := noCursor(call); err != nil {
		return nil, err
	}
	templates := []wireResourceTemplate{}
	for _, resource := range m.set.Resources() {
		if !m.listable(ctx, resource.Scope, resource.Authorize) {
			continue
		}
		templates = append(templates, wireResourceTemplate{
			URITemplate: m.options.ResourceBase + resource.URITemplate, Name: resource.Name,
			Title: resource.Title, Description: resource.Description, MimeType: resource.MimeType,
		})
	}
	return json.Marshal(struct {
		ResourceTemplates []wireResourceTemplate `json:"resourceTemplates"`
		TTLMs             int64                  `json:"ttlMs"`
		CacheScope        CacheScope             `json:"cacheScope"`
	}{templates, 0, CachePrivate})
}

type resourceContents struct {
	URI      string          `json:"uri"`
	MimeType string          `json:"mimeType,omitempty"`
	Text     string          `json:"text"`
	Meta     json.RawMessage `json:"_meta,omitempty"`
}

func (m *mounted) readResource(ctx context.Context, call *Call) (json.RawMessage, error) {
	var params struct {
		URI string `json:"uri"`
	}
	if err := call.DecodeParams(&params); err != nil {
		return nil, err
	}
	if strings.HasPrefix(params.URI, pwruntime.SkillScheme) {
		return m.readSkillFile(params.URI)
	}
	if m.renderer() != nil {
		if params.URI == m.pages.viewURI {
			return m.viewResource(params.URI, "")
		}
		if tool, ok := strings.CutPrefix(params.URI, m.pages.viewURI+"/"); ok && m.showsPageFor(tool) {
			return m.viewResource(params.URI, tool)
		}
	}
	relative, ok := strings.CutPrefix(params.URI, m.options.ResourceBase)
	if !ok {
		return nil, InvalidParams("resource not found: " + params.URI)
	}
	resource, arguments, err := m.set.MatchResource(relative)
	if errors.Is(err, pwruntime.ErrResourceNotFound) {
		return nil, InvalidParams("resource not found: " + params.URI)
	}
	if err == nil && !m.allowed(ctx, resource.Scope) {
		return nil, m.refusal(ctx, resource.Scope, params.URI)
	}
	// A resource the caller may not read is answered as one that is not
	// there, as it is left out of the listings, unless signing in may let
	// the caller read it.
	if err == nil && !pwruntime.Permits(ctx, resource.Authorize) {
		if m.signInLifts(ctx, resource.Scope, resource.Authorize) {
			return nil, m.options.Challenge(resource.Scope)
		}
		return nil, InvalidParams("resource not found: " + params.URI)
	}
	if err != nil {
		return nil, InvalidParams(err.Error())
	}
	setSpanAttributes(ctx, otel.String(attributeResource, resource.Name), otel.String(attributeOperation, resource.Name))
	data, err := resource.Read(ctx, arguments)
	if err != nil {
		var argumentErr *pwruntime.ArgumentError
		switch {
		case errors.Is(err, pwruntime.ErrResourceNotFound):
			return nil, InvalidParams("resource not found: " + params.URI)
		case errors.As(err, &argumentErr):
			return nil, InvalidParams(argumentErr.Error())
		default:
			m.logger.logger.ErrorContext(ctx, "mcp resource read failed", "resource", resource.Name, "error", err)
			return nil, internalError()
		}
	}
	scope := CachePrivate
	if resource.Public {
		scope = CachePublic
	}
	return json.Marshal(struct {
		Contents   []resourceContents `json:"contents"`
		TTLMs      int64              `json:"ttlMs"`
		CacheScope CacheScope         `json:"cacheScope"`
	}{[]resourceContents{{URI: params.URI, MimeType: resource.MimeType, Text: string(data)}}, 0, scope})
}

// refuseScope is the answer to a capability the caller may not use: 403
// insufficient_scope on a protected endpoint, and "not found" otherwise.
//
// With no scope to ask for, as for an operation its Authorize hid, there is
// nothing to step up to, and it is answered as not found.
func (m *mounted) refuseScope(scope, name string) *Error {
	if m.options.StepUp && scope != "" {
		return insufficientScope(scope)
	}
	if strings.HasPrefix(name, "https://") || strings.HasPrefix(name, "http://") {
		return InvalidParams("resource not found: " + name)
	}
	return InvalidParams("unknown tool: " + name)
}
