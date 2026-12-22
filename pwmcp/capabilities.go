package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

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
	// Authorize reports whether the caller of this request holds a scope. An
	// empty scope is always allowed. A nil Authorize allows everything, which
	// is the development arrangement until the resource server is built
	// (milestone M2).
	//
	// A capability the caller may not use is not listed, and calling it is
	// answered as if it did not exist. Admitting that it exists would tell an
	// unauthorized caller what the application can do.
	Authorize func(ctx context.Context, scope string) bool
}

// Mount routes tools/list, tools/call, resources/list,
// resources/templates/list and resources/read to the set, and adds tools and
// resources to what server/discover advertises.
//
// The results are read through the caller's authorization, so they carry
// cacheScope "private" and a TTL of zero. A public resource read is the one
// exception, marked "public".
func Mount(server *Server, set *pwruntime.CapabilitySet, options MountOptions) {
	if options.ResourceBase == "" {
		panic("pwmcp: Mount needs a ResourceBase")
	}
	m := &mounted{set: set, options: options, logger: server}
	server.Route(MethodToolsList, m.listTools)
	server.Route(MethodToolsCall, m.callTool)
	server.Route(MethodResourcesList, m.listResources)
	server.Route(MethodResourceTemplatesList, m.listResourceTemplates)
	server.Route(MethodResourcesRead, m.readResource)
	if server.capabilities.Tools == nil {
		server.capabilities.Tools = &ToolsCapability{}
	}
	if server.capabilities.Resources == nil {
		server.capabilities.Resources = &ResourcesCapability{}
	}
}

type mounted struct {
	set     *pwruntime.CapabilitySet
	options MountOptions
	logger  *Server
}

func (m *mounted) allowed(ctx context.Context, scope string) bool {
	return scope == "" || m.options.Authorize == nil || m.options.Authorize(ctx, scope)
}

// visible reports whether this caller may see a tool. An app-only tool exists
// only for a client that declared the MCP Apps extension on this request. A
// client that did not is not a host, and listing such a tool to it would put
// UI plumbing into a model's context.
func (m *mounted) visible(ctx context.Context, call *Call, tool pwruntime.Tool) bool {
	if tool.Visibility == pwruntime.VisibleToAppOnly {
		if _, ok := call.Meta.ClientCapabilities.Extension(UIExtension); !ok {
			return false
		}
	}
	return m.allowed(ctx, tool.Scope)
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

type wireTool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Annotations  wireAnnotations `json:"annotations"`
	Meta         json.RawMessage `json:"_meta,omitempty"`
}

// appOnlyMeta is the MCP Apps marker for a tool the model must not see.
var appOnlyMeta = json.RawMessage(`{"ui":{"visibility":["app"]}}`)

func (m *mounted) listTools(ctx context.Context, call *Call) (json.RawMessage, error) {
	if err := noCursor(call); err != nil {
		return nil, err
	}
	tools := []wireTool{}
	for _, tool := range m.set.Tools() {
		if !m.visible(ctx, call, tool) {
			continue
		}
		entry := wireTool{
			Name:        tool.Name,
			Title:       tool.Title,
			Description: tool.Description,
			InputSchema: json.RawMessage(tool.InputSchema),
			Annotations: wireAnnotations{
				ReadOnlyHint:    tool.Annotations.ReadOnly,
				DestructiveHint: tool.Annotations.Destructive,
				IdempotentHint:  tool.Annotations.Idempotent,
				OpenWorldHint:   tool.Annotations.OpenWorld,
			},
		}
		if tool.OutputSchema != "" {
			entry.OutputSchema = json.RawMessage(tool.OutputSchema)
		}
		if tool.Visibility == pwruntime.VisibleToAppOnly {
			entry.Meta = appOnlyMeta
		}
		tools = append(tools, entry)
	}
	return json.Marshal(struct {
		Tools      []wireTool `json:"tools"`
		TTLMs      int64      `json:"ttlMs"`
		CacheScope CacheScope `json:"cacheScope"`
	}{tools, 0, CachePrivate})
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
}

// toolFailedMessage is what a caller is told about a failure the tool did not
// describe for it. The cause is in the server's log.
const toolFailedMessage = "the tool failed; the cause has been logged"

func (m *mounted) callTool(ctx context.Context, call *Call) (json.RawMessage, error) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := call.DecodeParams(&params); err != nil {
		return nil, err
	}
	tool, ok := m.set.Tool(params.Name)
	if !ok || !m.visible(ctx, call, tool) {
		return nil, InvalidParams("unknown tool: " + params.Name)
	}
	arguments := params.Arguments
	if len(arguments) == 0 || string(arguments) == "null" {
		arguments = json.RawMessage("{}")
	}
	if !isObject(arguments) {
		return toolError("arguments must be an object")
	}

	outcome, err := tool.Call(ctx, arguments)
	if err != nil {
		var argumentErr *pwruntime.ArgumentError
		switch {
		case errors.As(err, &argumentErr):
			// An argument the model got wrong is a tool error. The spec keeps
			// it out of JSON-RPC errors, so that the model sees it and can
			// correct the call.
			return toolError(argumentErr.Error())
		default:
			if message, ok := pwruntime.ToolFailureMessage(err); ok {
				return toolError(message)
			}
			m.logger.logger.ErrorContext(ctx, "mcp tool failed", "tool", tool.Name, "error", err)
			return toolError(toolFailedMessage)
		}
	}
	if tool.OutputSchema != "" && len(outcome.Structured) == 0 {
		m.logger.logger.ErrorContext(ctx, "mcp tool declared an output schema but returned no structured result", "tool", tool.Name)
		return toolError(toolFailedMessage)
	}
	// Text defaults to the structured result itself. The spec asks for the
	// JSON in a text block too, for clients that ignore structuredContent.
	text := outcome.Text
	if text == "" {
		text = string(outcome.Structured)
	}
	return json.Marshal(callToolResult{
		Content:           []textContent{{"text", text}},
		StructuredContent: outcome.Structured,
		TTLMs:             0,
		CacheScope:        CachePrivate,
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
	for _, resource := range m.set.Resources() {
		uri, concrete := resource.ConcreteURI()
		if !concrete || !m.allowed(ctx, resource.Scope) {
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
		if !m.allowed(ctx, resource.Scope) {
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
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

func (m *mounted) readResource(ctx context.Context, call *Call) (json.RawMessage, error) {
	var params struct {
		URI string `json:"uri"`
	}
	if err := call.DecodeParams(&params); err != nil {
		return nil, err
	}
	relative, ok := strings.CutPrefix(params.URI, m.options.ResourceBase)
	if !ok {
		return nil, InvalidParams("resource not found: " + params.URI)
	}
	resource, arguments, err := m.set.MatchResource(relative)
	if errors.Is(err, pwruntime.ErrResourceNotFound) || (err == nil && !m.allowed(ctx, resource.Scope)) {
		return nil, InvalidParams("resource not found: " + params.URI)
	}
	if err != nil {
		return nil, InvalidParams(err.Error())
	}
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
	}{[]resourceContents{{params.URI, resource.MimeType, string(data)}}, 0, scope})
}
