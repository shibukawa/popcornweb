package pwmcp

import (
	"context"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// onlyAdmins is a role check of the kind ToolOptions.Authorize holds.
func onlyAdmins(ctx context.Context) error {
	if pwruntime.RequestAuthentication(ctx).Subject != "admin" {
		return pwruntime.Forbidden(pwruntime.Problem{Code: "admins_only", Message: "only administrators"})
	}
	return nil
}

func authorizeEndpoint(t *testing.T) *Endpoint {
	t.Helper()
	set := &pwruntime.CapabilitySet{}
	set.RegisterTool(pwruntime.Tool{
		Name: "users.promote", InputSchema: `{"type":"object"}`, Authorize: onlyAdmins,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{Text: "promoted"}, nil
		},
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "notes.ping", InputSchema: `{"type":"object"}`,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
			return pwruntime.ToolOutcome{Text: "pong"}, nil
		},
	})
	set.RegisterResource(pwruntime.Resource{
		Name: "audit.log", URITemplate: "audit", Authorize: onlyAdmins,
		InputSchema: `{"type":"object"}`,
		Read:        func(context.Context, []byte) ([]byte, error) { return []byte(`{"entries":[]}`), nil },
	})
	endpoint, err := NewEndpoint(EndpointSettings{Path: "/mcp", Origin: "https://app.example.com", Capabilities: set,
		Bundle: "none", Info: Implementation{Name: "app", Version: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func as(subject string) context.Context {
	return pwruntime.WithAuthentication(context.Background(), pwruntime.Authentication{Authenticated: true, Subject: subject, Method: "session"})
}

// An operation's Authorize hides it from a caller it refuses, on every list,
// and refuses it by name too, whatever the entry.
func TestAuthorizeHidesAndRefuses(t *testing.T) {
	endpoint := authorizeEndpoint(t)
	for _, testCase := range []struct {
		name, method, tool, params string
		admin, other               string
	}{
		{"tools/list", MethodToolsList, "", "", `"users.promote"`, `"notes.ping"`},
		{"resources/list", MethodResourcesList, "", "", `"audit.log"`, `"resources":[`},
		{"tools/call", MethodToolsCall, "users.promote", `"name":"users.promote","arguments":{}`, `promoted`, `unknown tool: users.promote`},
		{"resources/read", MethodResourcesRead, "https://app.example.com/_r/audit", `"uri":"https://app.example.com/_r/audit"`, `entries`, `resource not found`},
		{"the twin tool", MethodToolsCall, "audit.log", `"name":"audit.log","arguments":{}`, `entries`, `unknown tool: audit.log`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			admin, _ := serveAs(t, endpoint, as("admin"), testCase.method, testCase.tool, testCase.params)
			if !strings.Contains(string(admin.Body), testCase.admin) {
				t.Errorf("as an administrator: %s", admin.Body)
			}
			other, _ := serveAs(t, endpoint, as("someone"), testCase.method, testCase.tool, testCase.params)
			if !strings.Contains(string(other.Body), testCase.other) {
				t.Errorf("as someone else: %s", other.Body)
			}
			if testCase.method == MethodToolsList || testCase.method == MethodResourcesList {
				if strings.Contains(string(other.Body), testCase.admin) {
					t.Errorf("a refused operation is listed: %s", other.Body)
				}
			}
		})
	}
}

// The direct entries answer the refusal with the Problem Authorize returned.
func TestAuthorizeOnTheDirectEntries(t *testing.T) {
	endpoint := authorizeEndpoint(t)
	for _, request := range []DirectRequest{
		direct("POST", "/_tool/users.promote", "", "application/json", `{}`),
		direct("GET", "/_r/audit", "", "", ""),
	} {
		refused := endpoint.ServeDirect(as("someone"), request)
		if refused.Status != 403 || !strings.Contains(string(refused.Body), "admins_only") {
			t.Errorf("%s %s as someone else: %d %s", request.Method, request.Path, refused.Status, refused.Body)
		}
		if admitted := endpoint.ServeDirect(as("admin"), request); admitted.Status != 200 {
			t.Errorf("%s %s as an administrator: %d %s", request.Method, request.Path, admitted.Status, admitted.Body)
		}
	}
}

// A page's form reaches the tool through the same Call, so it is refused too.
func TestAuthorizeOnAPageForm(t *testing.T) {
	set := &pwruntime.CapabilitySet{}
	set.RegisterTool(pwruntime.Tool{Name: "users.promote", InputSchema: `{"type":"object"}`, Authorize: onlyAdmins,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }})
	tool, _ := set.Tool("users.promote")
	_, err := tool.Call(as("someone"), []byte(`{}`))
	if problem := pwruntime.MapProblem(err); problem.Status != 403 || problem.Code != "admins_only" {
		t.Errorf("refusal mapped to %+v", problem)
	}
	if _, err := tool.Call(as("admin"), []byte(`{}`)); err != nil {
		t.Errorf("an administrator was refused: %v", err)
	}
}
