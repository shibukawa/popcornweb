package pwmcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// meta is the _meta every well-formed request of this revision carries.
const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

// headers builds the lookup a transport would pass, from name-value pairs.
// Names are matched case-insensitively, as both transports do.
func headers(pairs ...string) func(string) string {
	values := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		values[strings.ToLower(pairs[i])] = pairs[i+1]
	}
	return func(name string) string { return values[strings.ToLower(name)] }
}

func testServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(Implementation{Name: "fixture", Version: "1.0.0"},
		WithCapabilities(ServerCapabilities{Tools: &ToolsCapability{}}),
		WithDiscoverCache(time.Hour, CachePublic),
		WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	s.Route(MethodToolsList, func(context.Context, *Call) (json.RawMessage, error) {
		return json.RawMessage(`{"tools":[],"ttlMs":0,"cacheScope":"private"}`), nil
	})
	s.Route(MethodToolsCall, func(_ context.Context, call *Call) (json.RawMessage, error) {
		var params struct {
			Name string `json:"name"`
		}
		if err := call.DecodeParams(&params); err != nil {
			return nil, err
		}
		switch params.Name {
		case "fails":
			return nil, errors.New("SELECT * FROM secrets failed")
		case "panics":
			panic("boom")
		case "unknown":
			return nil, InvalidParams("unknown tool: unknown")
		case "keeps-meta":
			return json.RawMessage(`{"content":[],"_meta":{"com.example/trace":"x"}}`), nil
		case "not-an-object":
			return json.RawMessage(`[]`), nil
		}
		return json.RawMessage(`{"content":[{"type":"text","text":"ok"}],"ttlMs":0,"cacheScope":"private"}`), nil
	})
	return s
}

// post sends one request through Serve with the headers a conforming client
// would send for it, unless the case overrides them.
func post(t *testing.T, s *Server, body string, header func(string) string) Response {
	t.Helper()
	return s.Serve(context.Background(), Request{Method: "POST", Header: header, Body: []byte(body)})
}

type wire struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  map[string]json.RawMessage
	Error   *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
}

func decode(t *testing.T, response Response) wire {
	t.Helper()
	var got wire
	if err := json.Unmarshal(response.Body, &got); err != nil {
		t.Fatalf("body is not JSON: %v\n%s", err, response.Body)
	}
	return got
}

// Baseline section 1.3: one endpoint, POST only. There is no GET stream and no
// session to DELETE.
func TestServeAcceptsOnlyPost(t *testing.T) {
	s := testServer(t)
	for _, method := range []string{"GET", "DELETE", "PUT"} {
		response := s.Serve(context.Background(), Request{Method: method})
		if response.Status != 405 || response.Allow != "POST" {
			t.Errorf("%s: status %d, Allow %q; want 405 and Allow POST", method, response.Status, response.Allow)
		}
	}
}

// Baseline sections 1.2 and 1.3: what is refused before a request reaches a
// handler, and the status each refusal carries.
func TestServeRefusesMalformedRequestsBeforeDispatch(t *testing.T) {
	s := testServer(t)
	toolsList := headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsList)
	for _, testCase := range []struct {
		name       string
		body       string
		header     func(string) string
		wantStatus int
		wantCode   int
	}{
		{"a body that is not JSON", `{"jsonrpc":`, toolsList, 400, CodeParseError},
		{"JSON that is not an object", `"hello"`, toolsList, 400, CodeInvalidRequest},
		{"a batch, which this protocol has no place for", `[{"jsonrpc":"2.0","id":1,"method":"tools/list"}]`, toolsList, 400, CodeInvalidRequest},
		{"a missing jsonrpc member", `{"id":1,"method":"tools/list","params":{` + meta + `}}`, toolsList, 400, CodeInvalidRequest},
		{"a missing method", `{"jsonrpc":"2.0","id":1,"params":{` + meta + `}}`, toolsList, 400, CodeInvalidRequest},
		{"a null id", `{"jsonrpc":"2.0","id":null,"method":"tools/list","params":{` + meta + `}}`, toolsList, 400, CodeInvalidRequest},
		{"an object id", `{"jsonrpc":"2.0","id":{},"method":"tools/list","params":{` + meta + `}}`, toolsList, 400, CodeInvalidRequest},

		{"no params, so no _meta", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, toolsList, 400, CodeInvalidParams},
		{"params without _meta", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, toolsList, 400, CodeInvalidParams},
		{"_meta without a protocol version", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/clientCapabilities":{}}}}`, toolsList, 400, CodeInvalidParams},
		{"_meta without client capabilities", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`, toolsList, 400, CodeInvalidParams},
		{"client capabilities that are not an object", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":true}}}`, toolsList, 400, CodeInvalidParams},
		{"a progress token that is an object", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{},"progressToken":{}}}}`, toolsList, 400, CodeInvalidParams},

		{"a version this server does not speak", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2099-01-01","io.modelcontextprotocol/clientCapabilities":{}}}}`,
			headers(HeaderProtocolVersion, "2099-01-01", HeaderMethod, MethodToolsList), 400, CodeUnsupportedProtocolVersion},

		{"no MCP-Protocol-Version header", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta + `}}`,
			headers(HeaderMethod, MethodToolsList), 400, CodeHeaderMismatch},
		{"an MCP-Protocol-Version header that disagrees with _meta", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta + `}}`,
			headers(HeaderProtocolVersion, "2025-11-25", HeaderMethod, MethodToolsList), 400, CodeHeaderMismatch},
		{"no Mcp-Method header", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta + `}}`,
			headers(HeaderProtocolVersion, ProtocolVersion), 400, CodeHeaderMismatch},
		{"an Mcp-Method header that names another method", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta + `}}`,
			headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall), 400, CodeHeaderMismatch},
		{"a tools/call without an Mcp-Name header", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"users.get",` + meta + `}}`,
			headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall), 400, CodeHeaderMismatch},
		{"an Mcp-Name header that names another tool", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"users.get",` + meta + `}}`,
			headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall, HeaderName, "users.retire"), 400, CodeHeaderMismatch},
		{"an Mcp-Name header with a broken base64 sentinel", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"users.get",` + meta + `}}`,
			headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall, HeaderName, "=?base64?***?="), 400, CodeHeaderMismatch},
		{"a resources/read without a uri", `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{` + meta + `}}`,
			headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodResourcesRead, HeaderName, "x"), 400, CodeInvalidParams},

		{"a method nobody routed", `{"jsonrpc":"2.0","id":1,"method":"prompts/list","params":{` + meta + `}}`,
			headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, "prompts/list"), 404, CodeMethodNotFound},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			response := post(t, s, testCase.body, testCase.header)
			if response.Status != testCase.wantStatus {
				t.Errorf("status %d, want %d\n%s", response.Status, testCase.wantStatus, response.Body)
			}
			got := decode(t, response)
			if got.Error == nil || got.Error.Code != testCase.wantCode {
				t.Fatalf("error %+v, want code %d\n%s", got.Error, testCase.wantCode, response.Body)
			}
			if got.JSONRPC != "2.0" {
				t.Errorf("jsonrpc %q, want 2.0", got.JSONRPC)
			}
		})
	}
}

// An UnsupportedProtocolVersion error tells the client what to retry with.
func TestUnsupportedVersionListsWhatIsSupported(t *testing.T) {
	response := post(t, testServer(t),
		`{"jsonrpc":"2.0","id":7,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2099-01-01","io.modelcontextprotocol/clientCapabilities":{}}}}`,
		headers(HeaderProtocolVersion, "2099-01-01", HeaderMethod, MethodToolsList))
	got := decode(t, response)
	var data struct {
		Supported []string `json:"supported"`
		Requested string   `json:"requested"`
	}
	if err := json.Unmarshal(got.Error.Data, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Supported) != 1 || data.Supported[0] != ProtocolVersion || data.Requested != "2099-01-01" {
		t.Errorf("data %+v", data)
	}
	if string(got.ID) != "7" {
		t.Errorf("id %s, want 7 echoed", got.ID)
	}
}

// A notification is accepted with 202 and no body.
func TestServeAcknowledgesNotifications(t *testing.T) {
	response := post(t, testServer(t), `{"jsonrpc":"2.0","method":"notifications/anything"}`, headers())
	if response.Status != 202 || len(response.Body) != 0 {
		t.Errorf("status %d, body %q; want 202 and no body", response.Status, response.Body)
	}
}

func TestDiscoverAdvertisesTheServer(t *testing.T) {
	response := post(t, testServer(t),
		`{"jsonrpc":"2.0","id":"d","method":"server/discover","params":{`+meta+`}}`,
		headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodDiscover))
	if response.Status != 200 || response.ContentType != "application/json" {
		t.Fatalf("status %d, content type %q\n%s", response.Status, response.ContentType, response.Body)
	}
	got := decode(t, response)
	var result struct {
		ResultType        string                    `json:"resultType"`
		SupportedVersions []string                  `json:"supportedVersions"`
		Capabilities      map[string]any            `json:"capabilities"`
		TTLMs             int64                     `json:"ttlMs"`
		CacheScope        string                    `json:"cacheScope"`
		Meta              map[string]Implementation `json:"_meta"`
	}
	raw, _ := json.Marshal(got.Result)
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.ResultType != ResultComplete {
		t.Errorf("resultType %q", result.ResultType)
	}
	if len(result.SupportedVersions) != 1 || result.SupportedVersions[0] != ProtocolVersion {
		t.Errorf("supportedVersions %v", result.SupportedVersions)
	}
	if _, ok := result.Capabilities["tools"]; !ok {
		t.Errorf("capabilities %v lack tools", result.Capabilities)
	}
	if _, ok := result.Capabilities["resources"]; ok {
		t.Errorf("capabilities %v offer resources nobody configured", result.Capabilities)
	}
	if result.TTLMs != time.Hour.Milliseconds() || result.CacheScope != "public" {
		t.Errorf("ttlMs %d, cacheScope %q", result.TTLMs, result.CacheScope)
	}
	if info := result.Meta[metaServerInfo]; info.Name != "fixture" || info.Version != "1.0.0" {
		t.Errorf("serverInfo %+v", info)
	}
}

func TestDiscoverDefaultsToAnAlreadyStaleAnswer(t *testing.T) {
	s := NewServer(Implementation{Name: "dev", Version: "0"})
	response := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+meta+`}}`,
		headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodDiscover))
	got := decode(t, response)
	if string(got.Result["ttlMs"]) != "0" || string(got.Result["cacheScope"]) != `"public"` {
		t.Errorf("ttlMs %s, cacheScope %s", got.Result["ttlMs"], got.Result["cacheScope"])
	}
}

func TestRouteRefusesToReplaceDiscover(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("routing server/discover did not panic")
		}
	}()
	NewServer(Implementation{}).Route(MethodDiscover, nil)
}

// What a handler returns, and how the server finishes or refuses it.
func TestServeFinishesHandlerResults(t *testing.T) {
	s := testServer(t)
	call := func(name string, header func(string) string) wire {
		t.Helper()
		response := post(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"`+name+`",`+meta+`}}`, header)
		return decode(t, response)
	}
	plain := func(name string) func(string) string {
		return headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsCall, HeaderName, name)
	}

	t.Run("resultType and serverInfo are filled in", func(t *testing.T) {
		got := call("ok", plain("ok"))
		if string(got.Result["resultType"]) != `"complete"` {
			t.Errorf("resultType %s", got.Result["resultType"])
		}
		if !strings.Contains(string(got.Result["_meta"]), `"name":"fixture"`) {
			t.Errorf("_meta %s lacks serverInfo", got.Result["_meta"])
		}
		if string(got.ID) != "3" {
			t.Errorf("id %s", got.ID)
		}
	})
	t.Run("a handler's own _meta is kept", func(t *testing.T) {
		got := call("keeps-meta", plain("keeps-meta"))
		if !strings.Contains(string(got.Result["_meta"]), `"com.example/trace":"x"`) {
			t.Errorf("_meta %s lost the handler's member", got.Result["_meta"])
		}
	})
	t.Run("an Mcp-Name sent with the base64 sentinel matches", func(t *testing.T) {
		encoded := "=?base64?" + base64.StdEncoding.EncodeToString([]byte("ok")) + "?="
		if got := call("ok", plain(encoded)); got.Error != nil {
			t.Errorf("error %+v", got.Error)
		}
	})
	t.Run("a handler's protocol error is passed through", func(t *testing.T) {
		if got := call("unknown", plain("unknown")); got.Error == nil || got.Error.Code != CodeInvalidParams {
			t.Errorf("error %+v", got.Error)
		}
	})
	t.Run("any other failure is an internal error that names nothing", func(t *testing.T) {
		got := call("fails", plain("fails"))
		if got.Error == nil || got.Error.Code != CodeInternalError || strings.Contains(got.Error.Message, "secrets") {
			t.Errorf("error %+v", got.Error)
		}
	})
	t.Run("a panic is an internal error", func(t *testing.T) {
		if got := call("panics", plain("panics")); got.Error == nil || got.Error.Code != CodeInternalError {
			t.Errorf("error %+v", got.Error)
		}
	})
	t.Run("a result that is not an object is an internal error", func(t *testing.T) {
		if got := call("not-an-object", plain("not-an-object")); got.Error == nil || got.Error.Code != CodeInternalError {
			t.Errorf("error %+v", got.Error)
		}
	})
}

// The handler sees the request's _meta, read once.
func TestCallCarriesTheRequestMeta(t *testing.T) {
	var seen RequestMeta
	s := NewServer(Implementation{Name: "x", Version: "1"})
	s.Route(MethodToolsList, func(_ context.Context, call *Call) (json.RawMessage, error) {
		seen = call.Meta
		return json.RawMessage(`{"tools":[]}`), nil
	})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientCapabilities":{"elicitation":{},"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}},` +
		`"io.modelcontextprotocol/clientInfo":{"name":"claude-code","version":"2.1.304"},` +
		`"progressToken":"p1","traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01","tracestate":7}}}`
	response := post(t, s, body, headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsList))
	if response.Status != 200 {
		t.Fatalf("status %d\n%s", response.Status, response.Body)
	}
	if seen.ClientInfo == nil || seen.ClientInfo.Name != "claude-code" {
		t.Errorf("clientInfo %+v", seen.ClientInfo)
	}
	if _, ok := seen.ClientCapabilities.Extension("io.modelcontextprotocol/ui"); !ok {
		t.Error("the ui extension was declared but is not seen")
	}
	if _, ok := seen.ClientCapabilities.Extension("io.modelcontextprotocol/tasks"); ok {
		t.Error("the tasks extension was not declared but is seen")
	}
	if !seen.ClientCapabilities.ElicitsForm() || seen.ClientCapabilities.ElicitsURL() {
		t.Error("an empty elicitation object declares form mode alone")
	}
	if string(seen.ProgressToken) != `"p1"` {
		t.Errorf("progressToken %s", seen.ProgressToken)
	}
	if seen.TraceParent == "" {
		t.Error("traceparent was not read")
	}
	if seen.TraceState != "" {
		t.Errorf("a tracestate that is not a string should be ignored, got %q", seen.TraceState)
	}
}

func TestElicitationModes(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		capabilities string
		form, url    bool
	}{
		{"none declared", `{}`, false, false},
		{"an empty object is form alone", `{"elicitation":{}}`, true, false},
		{"form named", `{"elicitation":{"form":{}}}`, true, false},
		{"url alone", `{"elicitation":{"url":{}}}`, false, true},
		{"both", `{"elicitation":{"form":{},"url":{}}}`, true, true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var c ClientCapabilities
			if err := json.Unmarshal([]byte(testCase.capabilities), &c); err != nil {
				t.Fatal(err)
			}
			if c.ElicitsForm() != testCase.form || c.ElicitsURL() != testCase.url {
				t.Errorf("form %v url %v, want %v %v", c.ElicitsForm(), c.ElicitsURL(), testCase.form, testCase.url)
			}
		})
	}
}

func TestHTTPHandler(t *testing.T) {
	server := httptest.NewServer(testServer(t).HTTPHandler())
	defer server.Close()

	t.Run("a conforming request", func(t *testing.T) {
		request, _ := http.NewRequest("POST", server.URL,
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{`+meta+`}}`))
		request.Header.Set("mcp-protocol-version", ProtocolVersion) // names match in any case
		request.Header.Set("MCP-METHOD", MethodToolsList)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 || response.Header.Get("Content-Type") != "application/json" {
			t.Errorf("status %d, content type %q", response.StatusCode, response.Header.Get("Content-Type"))
		}
	})
	t.Run("a GET", func(t *testing.T) {
		response, err := http.Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != 405 || response.Header.Get("Allow") != "POST" {
			t.Errorf("status %d, Allow %q", response.StatusCode, response.Header.Get("Allow"))
		}
	})
	t.Run("a body over the limit", func(t *testing.T) {
		response, err := http.Post(server.URL, "application/json",
			strings.NewReader(strings.Repeat(" ", MaxBodyBytes+1)))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("status %d, want 413", response.StatusCode)
		}
	})
}

// A large answer still carries its length, so a client never reads a cut-off
// tools/list as a whole one.
func TestWriteHTTPDeclaresContentLength(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 64<<10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		WriteHTTP(w, Response{Status: http.StatusOK, ContentType: "application/json", Body: body})
	}))
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.ContentLength != int64(len(body)) || len(response.TransferEncoding) != 0 {
		t.Fatalf("ContentLength = %d, TransferEncoding = %v, want %d and none", response.ContentLength, response.TransferEncoding, len(body))
	}
}
