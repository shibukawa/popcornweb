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

const resourceBase = "https://app.example.com/_r/"

// The definitions a generated init would register for a small application. Call
// and Read stand in for the generated closures: BindObject on the way in, the
// jsonbind encoder on the way out.
func fixtureSet() *pwruntime.CapabilitySet {
	set := &pwruntime.CapabilitySet{}
	set.RegisterTool(pwruntime.Tool{
		Name: "users.retire", Title: "Retire a user", Description: "Marks a user as retired.",
		InputSchema:  `{"type":"object","properties":{"id":{"type":"integer"},"reason":{"type":"string"}},"required":["id","reason"]}`,
		OutputSchema: `{"type":"object","properties":{"id":{"type":"integer"},"retired":{"type":"boolean"}}}`,
		Annotations:  pwruntime.Annotations{Destructive: true},
		Scope:        "users:write",
		Call: func(_ context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			var in struct {
				ID     int    `json:"id"`
				Reason string `json:"reason"`
			}
			if err := json.Unmarshal(arguments, &in); err != nil || in.Reason == "" {
				return pwruntime.ToolOutcome{}, &pwruntime.ArgumentError{Err: errors.New("Validation failed")}
			}
			switch in.ID {
			case 2:
				return pwruntime.ToolOutcome{}, pwruntime.ToolFailure("user 2 is already retired")
			case 3:
				return pwruntime.ToolOutcome{}, errors.New("UPDATE users failed: disk full")
			case 4:
				return pwruntime.ToolOutcome{}, nil // promised a structured result, gave none
			}
			return pwruntime.ToolOutcome{Structured: []byte(`{"id":1,"retired":true}`), Text: "User 1 is retired."}, nil
		},
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "users.reorder", Description: "Moves a row in the list view.",
		InputSchema: `{"type":"object"}`,
		Annotations: pwruntime.Annotations{Idempotent: true},
		Visibility:  pwruntime.VisibleToAppOnly,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{}, nil
		},
	})
	set.RegisterResource(pwruntime.Resource{
		Name: "users.get", Title: "A user", URITemplate: "users/{id}",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Scope:       "users:read",
		Read: func(_ context.Context, arguments []byte) ([]byte, error) {
			var in struct {
				ID any `json:"id"`
			}
			_ = json.Unmarshal(arguments, &in)
			switch id := in.ID.(type) {
			case float64:
				if id == 404 {
					return nil, pwruntime.ErrResourceNotFound
				}
				if id == 500 {
					return nil, errors.New("SELECT failed")
				}
				return []byte(`{"id":` + string(arguments[6:len(arguments)-1]) + `,"name":"Ann"}`), nil
			default:
				return nil, &pwruntime.ArgumentError{Err: errors.New("Validation failed")}
			}
		},
	})
	set.RegisterResource(pwruntime.Resource{
		Name: "announcements", URITemplate: "announcements", Public: true,
		InputSchema: `{"type":"object"}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{"items":[]}`), nil },
	})
	return set
}

// scopes builds an Authorize that grants exactly these scopes.
func scopes(granted ...string) func(context.Context, string) bool {
	return func(_ context.Context, scope string) bool {
		for _, s := range granted {
			if s == scope {
				return true
			}
		}
		return false
	}
}

func mountedServer(t *testing.T, authorize func(context.Context, string) bool) *Server {
	t.Helper()
	s := NewServer(Implementation{Name: "app", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, fixtureSet(), MountOptions{ResourceBase: resourceBase, Authorize: authorize})
	return s
}

// request sends one method with the headers a conforming client sends. ui
// declares the MCP Apps extension on the request.
func request(t *testing.T, s *Server, method, params string, ui bool) wire {
	t.Helper()
	capabilities := `{}`
	if ui {
		capabilities = `{"extensions":{"io.modelcontextprotocol/ui":{}}}`
	}
	metaMember := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":` + capabilities + `}`
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + metaMember
	if params != "" {
		body += "," + params
	}
	body += "}}"
	pairs := []string{HeaderProtocolVersion, ProtocolVersion, HeaderMethod, method}
	var addressed struct {
		Name string `json:"name"`
		URI  string `json:"uri"`
	}
	_ = json.Unmarshal([]byte("{"+params+"}"), &addressed)
	switch method {
	case MethodToolsCall:
		pairs = append(pairs, HeaderName, addressed.Name)
	case MethodResourcesRead:
		pairs = append(pairs, HeaderName, addressed.URI)
	}
	return decode(t, post(t, s, body, headers(pairs...)))
}

func names(t *testing.T, result map[string]json.RawMessage, member, field string) []string {
	t.Helper()
	var items []map[string]any
	if err := json.Unmarshal(result[member], &items); err != nil {
		t.Fatalf("%s: %v", member, err)
	}
	var out []string
	for _, item := range items {
		out = append(out, item[field].(string))
	}
	return out
}

func TestMountAdvertisesToolsAndResources(t *testing.T) {
	got := request(t, mountedServer(t, nil), MethodDiscover, "", false)
	var capabilities map[string]json.RawMessage
	_ = json.Unmarshal(got.Result["capabilities"], &capabilities)
	if _, ok := capabilities["tools"]; !ok {
		t.Error("tools not advertised")
	}
	if _, ok := capabilities["resources"]; !ok {
		t.Error("resources not advertised")
	}
}

func TestToolsListShowsWhatThisCallerMaySee(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		authorize func(context.Context, string) bool
		ui        bool
		want      string
	}{
		{"no authorization configured, not a host", nil, false, "announcements,users.get,users.retire"},
		{"no authorization configured, an MCP Apps host", nil, true, "announcements,users.get,users.retire,users.reorder"},
		{"without the scope", scopes(), true, "announcements,users.reorder"},
		{"with the scope", scopes("users:write"), false, "announcements,users.retire"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := request(t, mountedServer(t, testCase.authorize), MethodToolsList, "", testCase.ui)
			if got.Error != nil {
				t.Fatalf("error %+v", got.Error)
			}
			if listed := strings.Join(names(t, got.Result, "tools", "name"), ","); listed != testCase.want {
				t.Errorf("listed %q, want %q", listed, testCase.want)
			}
			if string(got.Result["cacheScope"]) != `"private"` || string(got.Result["ttlMs"]) != "0" {
				t.Errorf("cacheScope %s ttlMs %s", got.Result["cacheScope"], got.Result["ttlMs"])
			}
		})
	}
}

func TestToolsListDescribesEachTool(t *testing.T) {
	got := request(t, mountedServer(t, nil), MethodToolsList, "", true)
	var tools []map[string]json.RawMessage
	_ = json.Unmarshal(got.Result["tools"], &tools)
	byName := map[string]map[string]json.RawMessage{}
	for _, tool := range tools {
		var name string
		_ = json.Unmarshal(tool["name"], &name)
		byName[name] = tool
	}
	retire := byName["users.retire"]
	if string(retire["annotations"]) != `{"readOnlyHint":false,"destructiveHint":true,"idempotentHint":false,"openWorldHint":false}` {
		t.Errorf("annotations %s", retire["annotations"])
	}
	if !strings.Contains(string(retire["inputSchema"]), `"required":["id","reason"]`) || len(retire["outputSchema"]) == 0 {
		t.Errorf("schemas %s / %s", retire["inputSchema"], retire["outputSchema"])
	}
	if _, ok := retire["_meta"]; ok {
		t.Error("a tool the model may see carries the app-only marker")
	}
	reorder := byName["users.reorder"]
	if string(reorder["_meta"]) != `{"ui":{"visibility":["app"]}}` {
		t.Errorf("app-only marker %s", reorder["_meta"])
	}
	if _, ok := reorder["outputSchema"]; ok {
		t.Error("a tool without an output schema lists one")
	}
}

func TestToolsListRefusesACursor(t *testing.T) {
	got := request(t, mountedServer(t, nil), MethodToolsList, `"cursor":"page2"`, false)
	if got.Error == nil || got.Error.Code != CodeInvalidParams {
		t.Errorf("error %+v", got.Error)
	}
}

func TestToolsCall(t *testing.T) {
	type result struct {
		Content []struct {
			Type, Text string
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
	}
	read := func(got wire) result {
		var r result
		raw, _ := json.Marshal(got.Result)
		_ = json.Unmarshal(raw, &r)
		return r
	}
	s := mountedServer(t, nil)

	t.Run("success carries the summary and the structured result", func(t *testing.T) {
		r := read(request(t, s, MethodToolsCall, `"name":"users.retire","arguments":{"id":1,"reason":"moved"}`, false))
		if r.IsError || r.Content[0].Text != "User 1 is retired." || string(r.StructuredContent) != `{"id":1,"retired":true}` {
			t.Errorf("%+v", r)
		}
	})
	t.Run("arguments the binder refuses are a tool error the model can read", func(t *testing.T) {
		r := read(request(t, s, MethodToolsCall, `"name":"users.retire","arguments":{"id":1}`, false))
		if !r.IsError || !strings.Contains(r.Content[0].Text, "invalid arguments") {
			t.Errorf("%+v", r)
		}
	})
	t.Run("arguments that are not an object", func(t *testing.T) {
		r := read(request(t, s, MethodToolsCall, `"name":"users.retire","arguments":[1]`, false))
		if !r.IsError {
			t.Errorf("%+v", r)
		}
	})
	t.Run("missing arguments are an empty object", func(t *testing.T) {
		r := read(request(t, s, MethodToolsCall, `"name":"users.retire"`, false))
		if !r.IsError || !strings.Contains(r.Content[0].Text, "invalid arguments") {
			t.Errorf("%+v", r)
		}
	})
	t.Run("a ToolFailure is shown as written", func(t *testing.T) {
		r := read(request(t, s, MethodToolsCall, `"name":"users.retire","arguments":{"id":2,"reason":"x"}`, false))
		if !r.IsError || r.Content[0].Text != "user 2 is already retired" {
			t.Errorf("%+v", r)
		}
	})
	t.Run("any other failure is hidden", func(t *testing.T) {
		r := read(request(t, s, MethodToolsCall, `"name":"users.retire","arguments":{"id":3,"reason":"x"}`, false))
		if !r.IsError || strings.Contains(r.Content[0].Text, "disk") || r.Content[0].Text != toolFailedMessage {
			t.Errorf("%+v", r)
		}
	})
	t.Run("a promised structured result that is missing is a failure", func(t *testing.T) {
		r := read(request(t, s, MethodToolsCall, `"name":"users.retire","arguments":{"id":4,"reason":"x"}`, false))
		if !r.IsError {
			t.Errorf("%+v", r)
		}
	})
	t.Run("an unknown tool is a protocol error", func(t *testing.T) {
		got := request(t, s, MethodToolsCall, `"name":"users.delete"`, false)
		if got.Error == nil || got.Error.Code != CodeInvalidParams {
			t.Errorf("error %+v", got.Error)
		}
	})
	t.Run("an app-only tool does not exist for a client that is not a host", func(t *testing.T) {
		got := request(t, s, MethodToolsCall, `"name":"users.reorder"`, false)
		if got.Error == nil || got.Error.Code != CodeInvalidParams {
			t.Errorf("error %+v", got.Error)
		}
		if r := read(request(t, s, MethodToolsCall, `"name":"users.reorder"`, true)); r.IsError {
			t.Errorf("a host could not call it: %+v", r)
		}
	})
	t.Run("a tool outside the caller's scopes does not exist", func(t *testing.T) {
		got := request(t, mountedServer(t, scopes()), MethodToolsCall, `"name":"users.retire","arguments":{"id":1,"reason":"x"}`, false)
		if got.Error == nil || got.Error.Code != CodeInvalidParams || strings.Contains(got.Error.Message, "scope") {
			t.Errorf("error %+v", got.Error)
		}
	})
}

func TestResourcesListAndTemplates(t *testing.T) {
	s := mountedServer(t, scopes("users:read"))
	listed := request(t, s, MethodResourcesList, "", false)
	if got := strings.Join(names(t, listed.Result, "resources", "uri"), ","); got != resourceBase+"announcements" {
		t.Errorf("resources %q", got)
	}
	templates := request(t, s, MethodResourceTemplatesList, "", false)
	got := strings.Join(names(t, templates.Result, "resourceTemplates", "uriTemplate"), ",")
	if got != resourceBase+"announcements,"+resourceBase+"users/{id}" {
		t.Errorf("templates %q", got)
	}
	hidden := request(t, mountedServer(t, scopes()), MethodResourceTemplatesList, "", false)
	if got := strings.Join(names(t, hidden.Result, "resourceTemplates", "name"), ","); got != "announcements" {
		t.Errorf("without the scope, templates %q", got)
	}
}

func TestResourcesRead(t *testing.T) {
	s := mountedServer(t, scopes("users:read"))
	type contents struct {
		Contents []struct {
			URI, MimeType, Text string
		} `json:"contents"`
		CacheScope string `json:"cacheScope"`
	}
	read := func(got wire) contents {
		var c contents
		raw, _ := json.Marshal(got.Result)
		_ = json.Unmarshal(raw, &c)
		return c
	}

	t.Run("a matched URI is read with typed arguments", func(t *testing.T) {
		got := request(t, s, MethodResourcesRead, `"uri":"`+resourceBase+`users/42"`, false)
		c := read(got)
		if got.Error != nil || len(c.Contents) != 1 || c.Contents[0].Text != `{"id":42,"name":"Ann"}` ||
			c.Contents[0].MimeType != "application/json" || c.Contents[0].URI != resourceBase+"users/42" || c.CacheScope != "private" {
			t.Errorf("%+v %+v", c, got.Error)
		}
	})
	t.Run("a public resource is publicly cacheable", func(t *testing.T) {
		if c := read(request(t, s, MethodResourcesRead, `"uri":"`+resourceBase+`announcements"`, false)); c.CacheScope != "public" {
			t.Errorf("%+v", c)
		}
	})
	for _, testCase := range []struct {
		name, uri, wantMessage string
		server                 *Server
	}{
		{"a URI outside the base", "https://elsewhere.example/_r/users/1", "resource not found", s},
		{"a URI no template matches", resourceBase + "teams/1", "resource not found", s},
		{"a read that finds nothing", resourceBase + "users/404", "resource not found", s},
		{"a value the binder refuses", resourceBase + "users/abc", "invalid arguments", s},
		{"a resource outside the caller's scopes", resourceBase + "users/42", "resource not found", mountedServer(t, scopes())},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := request(t, testCase.server, MethodResourcesRead, `"uri":"`+testCase.uri+`"`, false)
			if got.Error == nil || got.Error.Code != CodeInvalidParams || !strings.Contains(got.Error.Message, testCase.wantMessage) {
				t.Errorf("error %+v", got.Error)
			}
		})
	}
	t.Run("a failing read is an internal error that names nothing", func(t *testing.T) {
		got := request(t, s, MethodResourcesRead, `"uri":"`+resourceBase+`users/500"`, false)
		if got.Error == nil || got.Error.Code != CodeInternalError || strings.Contains(got.Error.Message, "SELECT") {
			t.Errorf("error %+v", got.Error)
		}
	})
}

func TestMountNeedsAResourceBase(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Mount without a ResourceBase did not panic")
		}
	}()
	Mount(NewServer(Implementation{}), &pwruntime.CapabilitySet{}, MountOptions{})
}
