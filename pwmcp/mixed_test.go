package pwmcp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/shibukawa/popcornweb/pwruntime"
)

// A notes app on an endpoint that answers anonymous callers: anyone may list
// notes; adding one needs notes:write; "me" needs an account; purging is for
// nobody here.
func mixedServer(t *testing.T) *Server {
	t.Helper()
	set := &pwruntime.CapabilitySet{}
	read := func(context.Context, []byte) ([]byte, error) { return []byte(`{"items":[]}`), nil }
	call := func(context.Context, []byte) (pwruntime.ToolOutcome, error) {
		return pwruntime.ToolOutcome{Structured: []byte(`{}`)}, nil
	}
	set.RegisterResource(pwruntime.Resource{Name: "notes.list", URITemplate: "notes", InputSchema: `{"type":"object"}`, Read: read})
	set.RegisterResource(pwruntime.Resource{Name: "me", URITemplate: "me", InputSchema: `{"type":"object"}`, Read: read,
		Authorize: func(ctx context.Context) error {
			if pwruntime.IdentityOf(ctx) != pwruntime.IdentityAccount {
				return pwruntime.Unauthorized()
			}
			return nil
		}})
	set.RegisterTool(pwruntime.Tool{Name: "notes.add", InputSchema: `{"type":"object"}`, Scope: "notes:write",
		Annotations: pwruntime.Annotations{Idempotent: true}, Call: call})
	set.RegisterTool(pwruntime.Tool{Name: "admin.purge", InputSchema: `{"type":"object"}`, Call: call,
		Authorize: func(context.Context) error { return pwruntime.Forbidden() }})
	s := NewServer(Implementation{Name: "notes", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, set, MountOptions{
		ResourceBase: resourceBase, Bundle: false, StepUp: true,
		Authorize: func(ctx context.Context, scope string) bool { return pwruntime.HoldsScope(ctx, scope) },
		Challenge: func(scope string) *Error {
			return &Error{Code: CodeInvalidRequest, Message: "sign in to use this", Status: http.StatusUnauthorized,
				WWWAuthenticate: `Bearer resource_metadata="https://app.example.com/.well-known/oauth-protected-resource/mcp", scope="` + scope + `"`}
		},
	})
	return s
}

// postAs sends one 2026 request under an authentication.
func postAs(t *testing.T, s *Server, authentication pwruntime.Authentication, method, params string) Response {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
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
	if addressed.Name != "" {
		pairs = append(pairs, HeaderName, addressed.Name)
	}
	if addressed.URI != "" {
		pairs = append(pairs, HeaderName, addressed.URI)
	}
	ctx := pwruntime.WithAuthentication(context.Background(), authentication)
	return s.Serve(ctx, Request{Method: "POST", Header: headers(pairs...), Body: []byte(body)})
}

var (
	nobody      = pwruntime.Authentication{}
	readerToken = pwruntime.Authentication{Authenticated: true, Method: pwruntime.MethodBearer, Subject: "alice", Scope: []string{"notes:read"}}
	ownSession  = pwruntime.Authentication{Authenticated: true, Method: "session", Subject: "alice"}
)

func TestAnAnonymousCallerIsShownWhatSigningInAllows(t *testing.T) {
	s := mixedServer(t)
	var listed struct {
		Tools []struct {
			Name            string           `json:"name"`
			SecuritySchemes []map[string]any `json:"securitySchemes"`
			Meta            map[string]any   `json:"_meta"`
		} `json:"tools"`
	}
	got := decode(t, postAs(t, s, nobody, MethodToolsList, ""))
	_ = json.Unmarshal(got.Result["tools"], &listed.Tools)
	byName := map[string][]map[string]any{}
	for _, tool := range listed.Tools {
		byName[tool.Name] = tool.SecuritySchemes
		if tool.Meta["securitySchemes"] == nil {
			t.Errorf("%s: the hint is not mirrored in _meta", tool.Name)
		}
	}
	if schemes := byName["notes.add"]; len(schemes) != 1 || schemes[0]["type"] != "oauth2" || !strings.Contains(toJSON(schemes), "notes:write") {
		t.Errorf("notes.add: %v", schemes)
	}
	if schemes := byName["notes.list"]; len(schemes) != 1 || schemes[0]["type"] != "noauth" {
		t.Errorf("notes.list: %v", schemes)
	}
	if schemes := byName["me"]; len(schemes) != 1 || schemes[0]["type"] != "oauth2" {
		t.Errorf("me, which Authorize asks to sign in for: %v", schemes)
	}
	if _, ok := byName["admin.purge"]; ok {
		t.Errorf("admin.purge, which signing in would not allow, is listed")
	}
}

func TestACallThatNeedsSignInIsChallenged(t *testing.T) {
	s := mixedServer(t)
	response := postAs(t, s, nobody, MethodToolsCall, `"name":"notes.add","arguments":{}`)
	if response.Status != http.StatusUnauthorized || !strings.Contains(response.WWWAuthenticate, `scope="notes:write"`) ||
		!strings.Contains(response.WWWAuthenticate, "resource_metadata=") {
		t.Errorf("notes.add, anonymous: %d %q %s", response.Status, response.WWWAuthenticate, response.Body)
	}
	if response := postAs(t, s, nobody, MethodToolsCall, `"name":"notes.list","arguments":{}`); response.Status != 200 ||
		strings.Contains(string(response.Body), `"isError":true`) {
		t.Errorf("notes.list, anonymous: %d %s", response.Status, response.Body)
	}
	if response := postAs(t, s, nobody, MethodResourcesRead, `"uri":"`+resourceBase+`me"`); response.Status != http.StatusUnauthorized {
		t.Errorf("me, anonymous: %d %s", response.Status, response.Body)
	}
	if response := postAs(t, s, nobody, MethodToolsCall, `"name":"me","arguments":{}`); response.Status != http.StatusUnauthorized {
		t.Errorf("me's twin, anonymous: %d %s", response.Status, response.Body)
	}
	if response := postAs(t, s, nobody, MethodToolsCall, `"name":"admin.purge","arguments":{}`); response.Status == http.StatusUnauthorized ||
		!strings.Contains(string(response.Body), "unknown tool") {
		t.Errorf("admin.purge is not a sign-in matter: %d %s", response.Status, response.Body)
	}
	// A signed-in token that lacks the scope is asked for more, not to sign
	// in again.
	if response := postAs(t, s, readerToken, MethodToolsCall, `"name":"notes.add","arguments":{}`); response.Status != http.StatusForbidden ||
		!strings.Contains(response.WWWAuthenticate, "insufficient_scope") {
		t.Errorf("notes.add, narrow token: %d %q", response.Status, response.WWWAuthenticate)
	}
	if response := postAs(t, s, ownSession, MethodToolsCall, `"name":"notes.add","arguments":{}`); response.Status != 200 ||
		strings.Contains(string(response.Body), `"isError":true`) {
		t.Errorf("notes.add, session: %d %s", response.Status, response.Body)
	}
}

func TestAPageThatNeedsSignInIsChallenged(t *testing.T) {
	pwruntime.RegisterPageRoutes([]pwruntime.PageRoute{{Path: "/members"}})
	set := &pwruntime.CapabilitySet{}
	set.RegisterTool(pwruntime.Tool{Name: "noop", InputSchema: `{"type":"object"}`, Annotations: pwruntime.Annotations{Idempotent: true},
		Call: func(context.Context, []byte) (pwruntime.ToolOutcome, error) { return pwruntime.ToolOutcome{}, nil }})
	s := NewServer(Implementation{Name: "members", Version: "1"}, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	Mount(s, set, MountOptions{
		ResourceBase: resourceBase, StepUp: true,
		Authorize: func(ctx context.Context, scope string) bool { return pwruntime.HoldsScope(ctx, scope) },
		Challenge: func(string) *Error {
			return &Error{Code: CodeInvalidRequest, Message: "sign in", Status: 401, WWWAuthenticate: "Bearer"}
		},
		Pages: func(_ context.Context, path string) (pwruntime.PageDocument, error) {
			return pwruntime.PageDocument{Path: path, Status: http.StatusUnauthorized}, nil
		},
	})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/ui":{}}}},"name":"` + RenderPageTool + `","arguments":{"path":"/members"}}}`
	response := s.Serve(context.Background(), Request{Method: "POST", Body: []byte(body),
		Header: headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall, HeaderName, RenderPageTool)})
	if response.Status != http.StatusUnauthorized {
		t.Errorf("a page that needs sign-in, anonymous: %d %s", response.Status, response.Body)
	}
}

func toJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}
