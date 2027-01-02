package pwmcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/tinybind-go/httpbind"
)

// The direct entries in the OpenAPI document.
//
// An agent that reads server.openapi rather than speaking MCP finds the same
// operations there: each Resource as GET /_r/<template>, each Tool a model may
// call as POST /_tool/<name>, with the schemas, the scope and the approval the
// MCP listing carries. Without them the document described only the
// handlers, and an application written in Resources and Tools looked empty.
// Tools only an MCP Apps view or a page calls are left out, as tools/list
// leaves them out for the model.

// openAPISecurityScheme names the bearer token the direct entries take.
const openAPISecurityScheme = "popcornweb_bearer"

// OpenAPIDocument returns the application's OpenAPI document: the handlers'
// fragments, assembled by tinybind, with the endpoint's direct entries added.
// A nil endpoint serves the handlers' document alone.
func (e *Endpoint) OpenAPIDocument() ([]byte, error) {
	base, err := httpbind.AssembleOpenAPI()
	if err != nil {
		// tinybind does not export its "nothing registered" error, so it is
		// recognised by its message: an application with no handlers but
		// with Resources and Tools still has a document to publish.
		if e == nil || !strings.Contains(err.Error(), "no OpenAPI fragments registered") {
			return nil, err
		}
		base = nil
	}
	if e == nil {
		return base, nil
	}
	return e.addDirectEntries(base)
}

// ServeOpenAPI answers a request for the document.
func (e *Endpoint) ServeOpenAPI(w http.ResponseWriter, r *http.Request) {
	document, err := e.OpenAPIDocument()
	if err != nil {
		httpbind.WriteError(w, r, httpbind.Internal(err))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(document)
	}
}

func (e *Endpoint) addDirectEntries(base []byte) ([]byte, error) {
	document := map[string]any{}
	if len(base) > 0 {
		if err := json.Unmarshal(base, &document); err != nil {
			return nil, fmt.Errorf("pwmcp: read the assembled OpenAPI document: %w", err)
		}
	} else {
		document["openapi"] = "3.1.0"
		document["info"] = map[string]any{"title": "Application API", "version": "0.0.0"}
	}
	paths, _ := document["paths"].(map[string]any)
	if paths == nil {
		paths = map[string]any{}
		document["paths"] = paths
	}
	add := func(path, method string, operation map[string]any) error {
		item, _ := paths[path].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[path] = item
		}
		if _, taken := item[method]; taken {
			return fmt.Errorf("pwmcp: OpenAPI path %s %s is both a handler and a direct entry", strings.ToUpper(method), path)
		}
		item[method] = operation
		return nil
	}
	secured := false
	for _, resource := range e.set.Resources() {
		path, query := resource.PathTemplate()
		operation, uses := e.resourceOperation(resource, path, query)
		secured = secured || uses
		if err := add(ResourcePathPrefix+path, "get", operation); err != nil {
			return nil, err
		}
	}
	for _, tool := range e.set.Tools() {
		if tool.Visibility == pwruntime.VisibleToAppOnly {
			continue
		}
		operation, uses := e.toolOperation(tool)
		secured = secured || uses
		if err := add(ToolPathPrefix+tool.Name, "post", operation); err != nil {
			return nil, err
		}
	}
	if secured {
		components, _ := document["components"].(map[string]any)
		if components == nil {
			components = map[string]any{}
			document["components"] = components
		}
		schemes, _ := components["securitySchemes"].(map[string]any)
		if schemes == nil {
			schemes = map[string]any{}
			components["securitySchemes"] = schemes
		}
		schemes[openAPISecurityScheme] = map[string]any{
			"type":        "http",
			"scheme":      "bearer",
			"description": "An access token for the MCP endpoint's protected resource; its metadata is at /.well-known/oauth-protected-resource.",
		}
	}
	return json.MarshalIndent(document, "", "  ")
}

func (e *Endpoint) resourceOperation(resource pwruntime.Resource, path string, query []string) (map[string]any, bool) {
	input := schemaObject(resource.InputSchema)
	properties, _ := input["properties"].(map[string]any)
	required := map[string]bool{}
	if list, ok := input["required"].([]any); ok {
		for _, name := range list {
			if text, ok := name.(string); ok {
				required[text] = true
			}
		}
	}
	parameter := func(name, in string) map[string]any {
		schema, _ := properties[name].(map[string]any)
		if schema == nil {
			schema = map[string]any{"type": "string"}
		}
		out := map[string]any{"name": name, "in": in, "schema": schema}
		if in == "path" || required[name] {
			out["required"] = true
		}
		if in == "query" {
			if kind, _ := schema["type"].(string); kind == "array" {
				out["style"] = "form"
				out["explode"] = false
			}
		}
		return out
	}
	var parameters []any
	for _, name := range pathVariables(path) {
		parameters = append(parameters, parameter(name, "path"))
	}
	for _, name := range query {
		parameters = append(parameters, parameter(name, "query"))
	}
	contentType := resource.MimeType
	if contentType == "" {
		contentType = "application/json"
	}
	operation := map[string]any{
		"operationId": resource.Name,
		"tags":        []any{pwruntime.GroupOf(resource.Name)},
		"responses": map[string]any{
			"200":     response("The resource.", contentType, resource.OutputSchema),
			"default": problemResponseDocument(),
		},
	}
	describe(operation, resource.Title, resource.Description, "")
	if len(parameters) > 0 {
		operation["parameters"] = parameters
	}
	uses := e.secure(operation, resource.Scope, resource.Public)
	return operation, uses
}

func (e *Endpoint) toolOperation(tool pwruntime.Tool) (map[string]any, bool) {
	note := ""
	switch {
	case tool.Approval:
		note = "Asks for the person's approval before it runs. A Personal Agent Protocol agent is answered 403 approval_required with the operation to approve, and retries with Poppy-Approval. Any other caller is answered 428 confirmation_required with a page the signed-in person answers, and repeats the same call once they have."
	case tool.Asks:
		note = "May ask for the person's confirmation before it changes anything: the call is answered 428 confirmation_required with a page the signed-in person answers, and repeated with the same arguments once they have."
	}
	output := tool.OutputSchema
	if output == "" {
		output = `{"type":"object","properties":{"text":{"type":"string"}}}`
	}
	operation := map[string]any{
		"operationId": tool.Name,
		"tags":        []any{pwruntime.GroupOf(tool.Name)},
		"requestBody": map[string]any{
			"content": map[string]any{
				"application/json": map[string]any{"schema": schemaObject(tool.InputSchema)},
			},
		},
		"responses": map[string]any{
			"200":     response("The result.", "application/json", output),
			"default": problemResponseDocument(),
		},
		"x-popcornweb-annotations": map[string]any{
			"readOnlyHint":    tool.Annotations.ReadOnly,
			"destructiveHint": tool.Annotations.Destructive,
			"idempotentHint":  tool.Annotations.Idempotent,
			"openWorldHint":   tool.Annotations.OpenWorld,
		},
	}
	if tool.Approval || tool.Asks {
		operation["x-popcornweb-approval"] = true
	}
	describe(operation, tool.Title, tool.Description, note)
	uses := e.secure(operation, tool.Scope, false)
	return operation, uses
}

// secure states who may call the operation, by the rule ServeDirect applies:
// a public Resource needs nothing; otherwise the bearer token, with the
// operation's scope. Under server.mcp_anonymous an operation without a scope
// is reachable unsigned, so the token is optional there. It reports whether
// the bearer scheme was named.
func (e *Endpoint) secure(operation map[string]any, scope string, public bool) bool {
	if e.auth == nil {
		return false
	}
	if public {
		operation["security"] = []any{}
		return false
	}
	scopes := []any{}
	if scope != "" {
		scopes = append(scopes, scope)
	}
	requirement := map[string]any{openAPISecurityScheme: scopes}
	if e.auth.anonymous && scope == "" {
		operation["security"] = []any{map[string]any{}, requirement}
	} else {
		operation["security"] = []any{requirement}
	}
	return true
}

func describe(operation map[string]any, title, description, note string) {
	if title != "" {
		operation["summary"] = title
	}
	text := description
	if note != "" {
		if text != "" {
			text += "\n\n"
		}
		text += note
	}
	if text != "" {
		operation["description"] = text
	}
}

func response(description, contentType, schema string) map[string]any {
	out := map[string]any{"description": description}
	if schema != "" {
		out["content"] = map[string]any{contentType: map[string]any{"schema": schemaObject(schema)}}
	} else {
		out["content"] = map[string]any{contentType: map[string]any{}}
	}
	return out
}

func problemResponseDocument() map[string]any {
	return map[string]any{
		"description": "A problem document (RFC 9457).",
		"content":     map[string]any{"application/problem+json": map[string]any{}},
	}
}

// schemaObject parses a capability's JSON Schema. A definition always carries
// a valid one, so a parse failure only means "anything".
func schemaObject(text string) map[string]any {
	var schema map[string]any
	if text == "" || json.Unmarshal([]byte(text), &schema) != nil || schema == nil {
		return map[string]any{"type": "object"}
	}
	delete(schema, "$schema")
	return schema
}

func pathVariables(path string) []string {
	var names []string
	for {
		open := strings.IndexByte(path, '{')
		if open < 0 {
			return names
		}
		end := strings.IndexByte(path[open:], '}')
		if end < 0 {
			return names
		}
		names = append(names, path[open+1:open+end])
		path = path[open+end+1:]
	}
}
