package pwtest_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwmcp"
	"github.com/shibukawa/popcornweb/pwruntime"
	"github.com/shibukawa/popcornweb/pwtest"
	"github.com/shibukawa/popcornweb/testutil"
)

func agentFixture(t *testing.T) *pwtest.Agent {
	t.Helper()
	set := &pwruntime.CapabilitySet{}
	set.RegisterTool(pwruntime.Tool{
		Name: "users.retire", Description: "Retires a user.",
		InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`,
		Annotations: pwruntime.Annotations{Destructive: true},
		Call: func(_ context.Context, arguments []byte) (pwruntime.ToolOutcome, error) {
			if !strings.Contains(string(arguments), `"id"`) {
				return pwruntime.ToolOutcome{}, &pwruntime.ArgumentError{Err: errors.New("Validation failed")}
			}
			return pwruntime.ToolOutcome{Structured: []byte(`{"ok":true}`), Text: "retired"}, nil
		},
	})
	set.RegisterTool(pwruntime.Tool{
		Name: "users.reorder", InputSchema: `{"type":"object"}`, Visibility: pwruntime.VisibleToAppOnly,
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil },
	})
	set.RegisterResource(pwruntime.Resource{
		Name: "users.get", URITemplate: "users/{id}", InputSchema: `{"type":"object","properties":{"id":{"type":"integer"}}}`,
		Read: func(context.Context, []byte) ([]byte, error) { return []byte(`{"name":"Ann"}`), nil },
	})
	endpoint, err := pwmcp.NewEndpoint(pwmcp.EndpointSettings{
		Path: "/mcp", Origin: "https://app.example.com", Capabilities: set, Bundle: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	return pwtest.NewAgent(t, testutil.NewHarness(t, endpoint.HTTPHandler()), "/mcp")
}

func TestAgentSeesWhatAModelSees(t *testing.T) {
	agent := agentFixture(t)
	if got := strings.Join(agent.ToolNames(), ","); got != "users.get,users.retire" {
		t.Errorf("a model is shown %s", got)
	}
	for _, tool := range agent.Tools() {
		if tool.Name == "users.retire" && !tool.Destructive {
			t.Error("the destructive hint was lost")
		}
		if tool.Name == "users.get" && !tool.ReadOnly {
			t.Error("the twin is not read-only")
		}
	}
	host := agent.AsHost()
	if got := strings.Join(host.ToolNames(), ","); got != "users.get,users.retire,users.reorder" {
		t.Errorf("a host is shown %s", got)
	}
	for _, tool := range host.Tools() {
		if tool.Name == "users.reorder" && !tool.AppOnly {
			t.Error("the app-only tool is not marked")
		}
	}
}

func TestAgentCallsAndReads(t *testing.T) {
	agent := agentFixture(t)
	result := agent.Call("users.retire", `{"id":3}`)
	if result.IsError || result.Text != "retired" || string(result.Structured) != `{"ok":true}` {
		t.Errorf("call %+v", result)
	}
	if failed := agent.Call("users.retire", `{}`); !failed.IsError || !strings.Contains(failed.Text, "invalid arguments") {
		t.Errorf("a refused call %+v", failed)
	}
	if _, failure := agent.CallRaw("users.missing", ""); failure == nil || failure.Code != pwmcp.CodeInvalidParams {
		t.Errorf("an unknown tool %+v", failure)
	}
	contents := agent.Read("https://app.example.com/_r/users/7")
	if string(contents.Data) != `{"name":"Ann"}` || contents.MimeType != "application/json" {
		t.Errorf("read %+v", contents)
	}
}

// An agent can call as a browser page of the deployment would. A foreign
// Origin is refused with a bare 403, which pwmcp's own tests cover.
func TestAgentSendsTheDeploymentsOrigin(t *testing.T) {
	agent := agentFixture(t)
	agent.Origin = "https://app.example.com"
	if len(agent.ToolNames()) == 0 {
		t.Error("the deployment's own origin was refused")
	}
}
