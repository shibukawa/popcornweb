package pwtest

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
)

// Agent is a test's MCP client: it calls an application's MCP endpoint the
// way an agent does, so a test can say what an agent sees, alongside the
// tests that say what a person sees in a browser.
//
// It speaks revision 2026-07-28, which has no session and no handshake. Each
// call is one POST carrying its own _meta and the headers the transport
// requires, so an Agent needs no setup beyond the endpoint's path. It runs
// through an Exchanger, so the same test runs on either transport:
//
//	agent := pwtest.NewAgent(t, testutil.NewHarness(t, handler), "/mcp")
//	result := agent.Call("users.retire", `{"id": 3, "reason": "moved"}`)
//	if result.IsError { ... }
//
// A JSON-RPC error fails the test, because it means the call never reached a
// tool. A tool's own failure is an IsError result, which the test inspects.
// CallRaw and RequestRaw are for tests that expect a protocol error.
type Agent struct {
	t        TestingT
	exchange Exchanger
	path     string
	host     bool
	nextID   int
	// Origin, when set, is sent as the Origin header, as a browser page would.
	Origin string
}

// Exchanger runs one request through a real server. testutil.Harness and
// fasttestutil.Harness both are one.
type Exchanger interface {
	Exchange(Request) Response
}

// NewAgent returns an agent calling the endpoint at path.
func NewAgent(t TestingT, exchange Exchanger, path string) *Agent {
	return &Agent{t: t, exchange: exchange, path: path}
}

// AsHost returns an agent that declares the MCP Apps extension
// (io.modelcontextprotocol/ui), as Claude or ChatGPT do. Such a client is
// also shown the operations meant for views.
func (a *Agent) AsHost() *Agent {
	host := *a
	host.host = true
	return &host
}

// Tool is one entry of tools/list.
type Tool struct {
	Name         string
	Title        string
	Description  string
	InputSchema  json.RawMessage
	OutputSchema json.RawMessage
	ReadOnly     bool
	Destructive  bool
	Idempotent   bool
	OpenWorld    bool
	// AppOnly is set when the tool is meant for views, not the model.
	AppOnly bool
	// View is the ui:// resource a host shows the tool's result in, which a
	// tool whose options name a Page has.
	View string
}

// ToolResult is what a tools/call returned.
type ToolResult struct {
	// Text is the first text block: the model's summary, or the structured
	// result serialized.
	Text       string
	Structured json.RawMessage
	IsError    bool
	// Page is the path of the page an MCP Apps host is given to show, and
	// PageHTML that page as an HTML fragment. Both are empty for a client
	// that is no host, or a tool that shows no page.
	Page     string
	PageHTML string
}

// ResourceContents is what a resources/read returned for one URI.
type ResourceContents struct {
	URI      string
	MimeType string
	// Data is the text, or the decoded blob.
	Data []byte
}

// ProtocolError is a JSON-RPC error.
type ProtocolError struct {
	Code    int
	Message string
	Data    json.RawMessage
	// Status is the HTTP status it came with.
	Status int
}

// Tools lists the tools this agent is shown.
func (a *Agent) Tools() []Tool {
	a.t.Helper()
	var result struct {
		Tools []struct {
			Name         string          `json:"name"`
			Title        string          `json:"title"`
			Description  string          `json:"description"`
			InputSchema  json.RawMessage `json:"inputSchema"`
			OutputSchema json.RawMessage `json:"outputSchema"`
			Annotations  struct {
				ReadOnly    bool `json:"readOnlyHint"`
				Destructive bool `json:"destructiveHint"`
				Idempotent  bool `json:"idempotentHint"`
				OpenWorld   bool `json:"openWorldHint"`
			} `json:"annotations"`
			Meta struct {
				UI struct {
					Visibility  []string `json:"visibility"`
					ResourceURI string   `json:"resourceUri"`
				} `json:"ui"`
			} `json:"_meta"`
		} `json:"tools"`
	}
	a.mustRequest("tools/list", "", "", &result)
	tools := make([]Tool, 0, len(result.Tools))
	for _, entry := range result.Tools {
		visibility := entry.Meta.UI.Visibility
		tools = append(tools, Tool{
			Name: entry.Name, Title: entry.Title, Description: entry.Description,
			InputSchema: entry.InputSchema, OutputSchema: entry.OutputSchema,
			ReadOnly: entry.Annotations.ReadOnly, Destructive: entry.Annotations.Destructive,
			Idempotent: entry.Annotations.Idempotent, OpenWorld: entry.Annotations.OpenWorld,
			AppOnly: len(visibility) == 1 && visibility[0] == "app",
			View:    entry.Meta.UI.ResourceURI,
		})
	}
	return tools
}

// ToolNames lists the names of the tools this agent is shown, in order.
func (a *Agent) ToolNames() []string {
	a.t.Helper()
	var names []string
	for _, tool := range a.Tools() {
		names = append(names, tool.Name)
	}
	return names
}

// Call calls a tool with a JSON arguments object, or "" for none.
func (a *Agent) Call(name, arguments string) ToolResult {
	a.t.Helper()
	result, failure := a.CallRaw(name, arguments)
	if failure != nil {
		a.t.Fatalf("tools/call %s: protocol error %d: %s", name, failure.Code, failure.Message)
	}
	return result
}

// CallRaw calls a tool and returns a protocol error instead of failing.
func (a *Agent) CallRaw(name, arguments string) (ToolResult, *ProtocolError) {
	a.t.Helper()
	params := `"name":` + quote(name)
	if arguments != "" {
		params += `,"arguments":` + arguments
	}
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
		Meta              struct {
			Page     string `json:"popcornweb/path"`
			PageHTML string `json:"popcornweb/html"`
		} `json:"_meta"`
	}
	if failure := a.request("tools/call", name, params, &result); failure != nil {
		return ToolResult{}, failure
	}
	out := ToolResult{Structured: result.StructuredContent, IsError: result.IsError, Page: result.Meta.Page, PageHTML: result.Meta.PageHTML}
	if len(result.Content) > 0 {
		out.Text = result.Content[0].Text
	}
	return out, nil
}

// Read reads a resource by its absolute URI.
func (a *Agent) Read(uri string) ResourceContents {
	a.t.Helper()
	var result struct {
		Contents []struct {
			URI      string `json:"uri"`
			MimeType string `json:"mimeType"`
			Text     string `json:"text"`
			Blob     string `json:"blob"`
		} `json:"contents"`
	}
	a.mustRequest("resources/read", uri, `"uri":`+quote(uri), &result)
	if len(result.Contents) == 0 {
		a.t.Fatalf("resources/read %s: no contents", uri)
		return ResourceContents{}
	}
	contents := result.Contents[0]
	data := []byte(contents.Text)
	if contents.Blob != "" {
		decoded, err := base64.StdEncoding.DecodeString(contents.Blob)
		if err != nil {
			a.t.Fatalf("resources/read %s: bad blob: %v", uri, err)
		}
		data = decoded
	}
	return ResourceContents{URI: contents.URI, MimeType: contents.MimeType, Data: data}
}

// RequestRaw sends any method with a params object's members (without
// braces, and without _meta, which the agent adds). name is the Mcp-Name
// header for the methods that carry one, or "". The result is decoded into
// out, unless the server answered with a protocol error.
func (a *Agent) RequestRaw(method, name, params string, out any) *ProtocolError {
	a.t.Helper()
	return a.request(method, name, params, out)
}

func (a *Agent) mustRequest(method, name, params string, out any) {
	a.t.Helper()
	if failure := a.request(method, name, params, out); failure != nil {
		a.t.Fatalf("%s: protocol error %d: %s", method, failure.Code, failure.Message)
	}
}

func (a *Agent) request(method, name, params string, out any) *ProtocolError {
	a.t.Helper()
	a.nextID++
	capabilities := `{}`
	if a.host {
		capabilities = `{"extensions":{"io.modelcontextprotocol/ui":{}}}`
	}
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientCapabilities":` + capabilities + `,` +
		`"io.modelcontextprotocol/clientInfo":{"name":"pwtest","version":"0"}}`
	members := meta
	if strings.TrimSpace(params) != "" {
		members += "," + params
	}
	body := `{"jsonrpc":"2.0","id":` + strconv.Itoa(a.nextID) + `,"method":` + quote(method) + `,"params":{` + members + `}}`
	header := map[string][]string{
		"Content-Type":         {"application/json"},
		"Accept":               {"application/json, text/event-stream"},
		"MCP-Protocol-Version": {"2026-07-28"},
		"Mcp-Method":           {method},
	}
	if name != "" {
		header["Mcp-Name"] = []string{headerValue(name)}
	}
	if a.Origin != "" {
		header["Origin"] = []string{a.Origin}
	}
	response := a.exchange.Exchange(Request{Method: "POST", Target: a.path, Header: header, Body: []byte(body)})
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body, &envelope); err != nil {
		a.t.Fatalf("%s: status %d, body is not JSON-RPC: %q", method, response.Status, response.Body)
		return &ProtocolError{Status: response.Status}
	}
	if envelope.Error != nil {
		return &ProtocolError{Code: envelope.Error.Code, Message: envelope.Error.Message, Data: envelope.Error.Data, Status: response.Status}
	}
	if out != nil {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			a.t.Fatalf("%s: result does not decode: %v\n%s", method, err, envelope.Result)
		}
	}
	return nil
}

func quote(text string) string {
	encoded, _ := json.Marshal(text)
	return string(encoded)
}

// headerValue applies the transport's encoding for a value that is not safe
// ASCII.
func headerValue(value string) string {
	for _, r := range value {
		if r < 0x20 || r > 0x7e {
			return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(value)) + "?="
		}
	}
	return value
}
