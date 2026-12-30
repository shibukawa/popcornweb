package pwmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// bundleSet has two additive tools and one destructive tool in the users
// group, and two resources, so that bundling has a write bundle, a read
// bundle and a destructive tool that stays alone.
func bundleSet() *pwruntime.CapabilitySet {
	set := &pwruntime.CapabilitySet{}
	echo := func(prefix string) func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
		return func(_ context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			var in struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(arguments, &in) != nil || in.Name == "" {
				return pwruntime.ToolOutcome{}, &pwruntime.ArgumentError{Err: errors.New("Validation failed")}
			}
			return pwruntime.ToolOutcome{Text: prefix + " " + in.Name}, nil
		}
	}
	nameSchema := `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`
	set.RegisterTool(pwruntime.Tool{Name: "users.invite", Description: "Invites a user.\nSends mail.", InputSchema: nameSchema,
		Annotations: pwruntime.Annotations{Idempotent: true, OpenWorld: true}, Call: echo("invited")})
	set.RegisterTool(pwruntime.Tool{Name: "users.update", Description: "Updates a user.", InputSchema: nameSchema,
		Annotations: pwruntime.Annotations{Idempotent: true}, Call: echo("updated")})
	set.RegisterTool(pwruntime.Tool{Name: "users.retire", Description: "Retires a user.", InputSchema: nameSchema,
		Annotations: pwruntime.Annotations{Destructive: true, OpenWorld: true}, Call: echo("retired")})
	read := func(name, template string) pwruntime.Resource {
		return pwruntime.Resource{Name: name, URITemplate: template,
			InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
			Read: func(_ context.Context, arguments []byte) ([]byte, error) {
				if strings.Contains(string(arguments), "404") {
					return nil, pwruntime.ErrResourceNotFound
				}
				return []byte(`{"from":"` + name + `"}`), nil
			}}
	}
	set.RegisterResource(read("users.get", "users/{id}"))
	set.RegisterResource(read("users.teams", "users/{id}/teams"))
	return set
}

func bundledServer(t *testing.T, bundle bool, authorize func(context.Context, string) bool) *Server {
	t.Helper()
	s := NewServer(Implementation{Name: "app", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, bundleSet(), MountOptions{ResourceBase: resourceBase, Bundle: bundle, Authorize: authorize})
	return s
}

func listedTools(t *testing.T, got wire) map[string]map[string]json.RawMessage {
	t.Helper()
	var tools []map[string]json.RawMessage
	if err := json.Unmarshal(got.Result["tools"], &tools); err != nil {
		t.Fatal(err)
	}
	byName := map[string]map[string]json.RawMessage{}
	for _, tool := range tools {
		var name string
		_ = json.Unmarshal(tool["name"], &name)
		byName[name] = tool
	}
	return byName
}

func keys(m map[string]map[string]json.RawMessage) string {
	var names []string
	for name := range m {
		names = append(names, name)
	}
	return strings.Join(sortedStrings(names), ",")
}

func sortedStrings(values []string) []string {
	for i := range values {
		for j := i + 1; j < len(values); j++ {
			if values[j] < values[i] {
				values[i], values[j] = values[j], values[i]
			}
		}
	}
	return values
}

func toolResultText(t *testing.T, got wire) (string, bool) {
	t.Helper()
	if got.Error != nil {
		t.Fatalf("protocol error %+v", got.Error)
	}
	var r struct {
		Content []struct{ Text string } `json:"content"`
		IsError bool                    `json:"isError"`
	}
	raw, _ := json.Marshal(got.Result)
	_ = json.Unmarshal(raw, &r)
	return r.Content[0].Text, r.IsError
}

func TestBundlingGroupsATiersOperations(t *testing.T) {
	tools := listedTools(t, request(t, bundledServer(t, true, nil), MethodToolsList, "", false))
	if got := keys(tools); got != "users.read,users.retire,users.write" {
		t.Fatalf("tools %s", got)
	}

	write := tools["users.write"]
	var description string
	_ = json.Unmarshal(write["description"], &description)
	if !strings.Contains(description, "- invite: Invites a user.") || strings.Contains(description, "Sends mail") ||
		!strings.Contains(description, "- update: Updates a user.") {
		t.Errorf("description %q", description)
	}
	schema := string(write["inputSchema"])
	for _, want := range []string{`"enum":["invite","update"]`, `"$id":"urn:popcornweb:operation:users.invite"`, `"const":"update"`, `"$ref":"#/$defs/invite"`} {
		if !strings.Contains(schema, want) {
			t.Errorf("bundle schema lacks %s:\n%s", want, schema)
		}
	}
	if strings.Contains(schema, "draft/2020-12/schema") {
		t.Error("a member's $schema was kept inside the bundle")
	}
	// Idempotent only if every member is, open-world if any member is.
	if got := string(write["annotations"]); got != `{"readOnlyHint":false,"destructiveHint":false,"idempotentHint":true,"openWorldHint":true}` {
		t.Errorf("write annotations %s", got)
	}
	if got := string(tools["users.read"]["annotations"]); got != `{"readOnlyHint":true,"destructiveHint":false,"idempotentHint":true,"openWorldHint":false}` {
		t.Errorf("read annotations %s", got)
	}
	// A destructive tool alone in its tier keeps its own name and schema.
	if got := string(tools["users.retire"]["annotations"]); !strings.Contains(got, `"destructiveHint":true`) {
		t.Errorf("retire annotations %s", got)
	}
	if strings.Contains(string(tools["users.retire"]["inputSchema"]), "action") {
		t.Error("a single operation was wrapped in a bundle")
	}
}

func TestBundledCalls(t *testing.T) {
	s := bundledServer(t, true, nil)
	for _, testCase := range []struct {
		name, tool, arguments string
		wantText              string
		wantError             bool
	}{
		{"an action and its args", "users.write", `{"action":"invite","args":{"name":"ann"}}`, "invited ann", false},
		{"the other action", "users.write", `{"action":"update","args":{"name":"bob"}}`, "updated bob", false},
		{"args the action refuses carry its schema", "users.write", `{"action":"invite","args":{}}`, `invite takes args matching: {"$schema"`, true},
		{"an unknown action lists the choices", "users.write", `{"action":"delete","args":{}}`, "action must be one of: invite, update", true},
		{"no action", "users.write", `{}`, "action must be one of", true},
		{"a read bundle reaches the resource", "users.read", `{"action":"teams","args":{"id":1}}`, `{"from":"users.teams"}`, false},
		{"a twin's not-found is a result the model reads", "users.read", `{"action":"get","args":{"id":404}}`, "nothing was found", true},
		{"a single operation is called directly", "users.retire", `{"name":"cy"}`, "retired cy", false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := request(t, s, MethodToolsCall, `"name":"`+testCase.tool+`","arguments":`+testCase.arguments, false)
			text, isError := toolResultText(t, got)
			if isError != testCase.wantError || !strings.Contains(text, testCase.wantText) {
				t.Errorf("isError %v, text %q; want %v, containing %q", isError, text, testCase.wantError, testCase.wantText)
			}
		})
	}
}

// A model sees bundles. A host also sees each operation by name, as an
// app-only tool, because its views call operations directly.
func TestABundlesMembersAreOfferedToHostsByName(t *testing.T) {
	s := bundledServer(t, true, nil)
	if got := request(t, s, MethodToolsCall, `"name":"users.invite","arguments":{"name":"ann"}`, false); got.Error == nil {
		t.Error("a model called a bundle member by its own name")
	}
	tools := listedTools(t, request(t, s, MethodToolsList, "", true))
	for _, name := range []string{"users.invite", "users.update", "users.get", "users.teams"} {
		tool, ok := tools[name]
		if !ok || string(tool["_meta"]) != `{"ui":{"visibility":["app"]}}` {
			t.Errorf("%s offered to the host as %v", name, tool)
		}
	}
	if _, ok := tools["users.retire"]["_meta"]; ok {
		t.Error("an operation the model already sees was listed twice")
	}
	text, isError := toolResultText(t, request(t, s, MethodToolsCall, `"name":"users.invite","arguments":{"name":"ann"}`, true))
	if isError || text != "invited ann" {
		t.Errorf("a host's direct call: %q %v", text, isError)
	}
}

// Operations that need different scopes, or that ask for approval, do not
// share a tool: an agent grants scopes and approves calls per tool, so a
// bundle would let one grant or one approval cover another operation.
func TestScopesAndApprovalSplitABundle(t *testing.T) {
	set := bundleSet()
	call := func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }
	for _, tool := range []pwruntime.Tool{
		{Name: "users.promote", Scope: "users:admin", Annotations: pwruntime.Annotations{Idempotent: true}},
		{Name: "users.demote", Scope: "users:admin", Annotations: pwruntime.Annotations{Idempotent: true}},
		{Name: "users.charge", Approval: true},
	} {
		tool.InputSchema, tool.Call = `{"type":"object"}`, call
		set.RegisterTool(tool)
	}
	s := NewServer(Implementation{Name: "app", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, set, MountOptions{ResourceBase: resourceBase, Bundle: true})
	tools := listedTools(t, request(t, s, MethodToolsList, "", false))
	if got := keys(tools); got != "users.charge,users.read,users.retire,users.write,users.write.users_admin" {
		t.Fatalf("tools %s", got)
	}
	if schema := string(tools["users.write.users_admin"]["inputSchema"]); !strings.Contains(schema, `"enum":["demote","promote"]`) {
		t.Errorf("the users:admin bundle:\n%s", schema)
	}
	if schema := string(tools["users.write"]["inputSchema"]); strings.Contains(schema, "promote") || strings.Contains(schema, "charge") {
		t.Errorf("the unscoped bundle:\n%s", schema)
	}
}

func TestUnbundledListsEveryOperation(t *testing.T) {
	tools := listedTools(t, request(t, bundledServer(t, false, nil), MethodToolsList, "", false))
	if got := keys(tools); got != "users.get,users.invite,users.retire,users.teams,users.update" {
		t.Errorf("tools %s", got)
	}
	// A twin keeps the resource's input and output schemas.
	if !strings.Contains(string(tools["users.get"]["inputSchema"]), `"id"`) {
		t.Errorf("twin schema %s", tools["users.get"]["inputSchema"])
	}
}

func TestMountRefusesAmbiguousNames(t *testing.T) {
	set := bundleSet()
	set.RegisterTool(pwruntime.Tool{Name: "users.write", InputSchema: `{"type":"object"}`,
		Annotations: pwruntime.Annotations{Destructive: true},
		Call:        func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }})
	defer func() {
		if recovered := recover(); recovered == nil || !strings.Contains(recovered.(string), "users.write is both") {
			t.Errorf("panic %v", recovered)
		}
	}()
	Mount(NewServer(Implementation{}), set, MountOptions{ResourceBase: resourceBase, Bundle: true})
}
