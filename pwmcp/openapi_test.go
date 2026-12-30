package pwmcp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// The OpenAPI document describes the direct entries beside the handlers, so
// an agent that reads it rather than speaking MCP finds the same operations.
func TestTheOpenAPIDocumentDescribesTheDirectEntries(t *testing.T) {
	set := directSet()
	set.RegisterTool(pwruntime.Tool{
		Name: "users.delete", Scope: "users:write", Approval: true, Title: "Delete a user",
		Annotations: pwruntime.Annotations{Destructive: true},
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`,
		Call:        func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil },
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "users.reorder", Visibility: pwruntime.VisibleToAppOnly, InputSchema: `{"type":"object"}`,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil },
	})
	endpoint, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Capabilities: set,
		AuthorizationServers: []string{"https://auth.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	base := []byte(`{"openapi":"3.1.0","info":{"title":"Shop","version":"1"},"paths":{"/healthz":{"get":{"operationId":"health"}}}}`)
	raw, err := endpoint.addDirectEntries(base)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Info       map[string]any                       `json:"info"`
		Paths      map[string]map[string]map[string]any `json:"paths"`
		Components struct {
			SecuritySchemes map[string]any `json:"securitySchemes"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	if document.Info["title"] != "Shop" || document.Paths["/healthz"]["get"] == nil {
		t.Errorf("the handlers' document was not kept: %s", raw)
	}
	read := document.Paths["/_r/users/{id}"]["get"]
	if read == nil {
		t.Fatalf("no GET /_r/users/{id}: %s", raw)
	}
	parameters, _ := json.Marshal(read["parameters"])
	if string(parameters) != `[{"in":"path","name":"id","required":true,"schema":{"type":"integer"}},{"in":"query","name":"fields","schema":{"type":"string"}}]` {
		t.Errorf("parameters = %s", parameters)
	}
	if security, _ := json.Marshal(document.Paths["/_r/invoices/{id}"]["get"]["security"]); string(security) != `[{"popcornweb_bearer":["billing:read"]}]` {
		t.Errorf("a scoped read's security = %s", security)
	}
	if security, _ := json.Marshal(document.Paths["/_r/posts/{id}"]["get"]["security"]); string(security) != `[]` {
		t.Errorf("a public read's security = %s", security)
	}
	remove := document.Paths["/_tool/users.delete"]["post"]
	if remove == nil || remove["x-popcornweb-approval"] != true || remove["summary"] != "Delete a user" {
		t.Errorf("POST /_tool/users.delete = %v", remove)
	}
	if hints, _ := remove["x-popcornweb-annotations"].(map[string]any); hints["destructiveHint"] != true {
		t.Errorf("annotations = %v", remove["x-popcornweb-annotations"])
	}
	if _, listed := document.Paths["/_tool/users.reorder"]; listed {
		t.Error("an app-only tool was described to agents")
	}
	if document.Components.SecuritySchemes[openAPISecurityScheme] == nil {
		t.Error("the bearer scheme is not declared")
	}
	// An application with no handlers still publishes its Resources and Tools.
	alone, err := endpoint.addDirectEntries(nil)
	if err != nil || len(alone) == 0 {
		t.Fatalf("without handlers: %v", err)
	}
	// A handler on a direct entry's path is a conflict, not a silent overwrite.
	if _, err := endpoint.addDirectEntries([]byte(`{"paths":{"/_tool/notes.ping":{"post":{}}}}`)); err == nil {
		t.Error("a handler at a direct entry's path was overwritten")
	}
}
