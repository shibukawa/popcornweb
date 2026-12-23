package pwmcp

import (
	"encoding/json"
	"fmt"
)

// The envelope is decoded with encoding/json into small concrete structs. The
// params and results stay json.RawMessage, so this package never reflects over
// an application type. Those are decoded by the generated codecs of the
// handler that owns them. The same compromise is made in contrib/jwt and
// pwruntime/cache.go.

// Implementation names a client or a server. It is the Implementation type of
// the schema, carried in clientInfo and serverInfo.
type Implementation struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	WebsiteURL  string `json:"websiteUrl,omitempty"`
}

// ClientCapabilities is what a client declared on this one request. The
// revision forbids inferring capabilities from an earlier request, which is
// why this is read from every request and lives on Call, not on a connection.
//
// Roots and sampling are omitted. Both are deprecated in this revision, and
// nothing this framework builds would rely on them.
type ClientCapabilities struct {
	Elicitation  *ElicitationCapability     `json:"elicitation,omitempty"`
	Extensions   map[string]json.RawMessage `json:"extensions,omitempty"`
	Experimental map[string]json.RawMessage `json:"experimental,omitempty"`
}

// ElicitationCapability is the elicitation member of ClientCapabilities. An
// empty object declares form mode alone.
type ElicitationCapability struct {
	Form json.RawMessage `json:"form,omitempty"`
	URL  json.RawMessage `json:"url,omitempty"`
}

// ElicitsForm reports whether the client accepts form-mode elicitation. That
// is the case when it named form, or when it declared elicitation with
// neither mode, which the spec reads as form alone.
func (c ClientCapabilities) ElicitsForm() bool {
	if c.Elicitation == nil {
		return false
	}
	return len(c.Elicitation.Form) > 0 || len(c.Elicitation.URL) == 0
}

// ElicitsURL reports whether the client accepts URL-mode elicitation, which is
// the only mode a server may use to ask for a secret.
func (c ClientCapabilities) ElicitsURL() bool {
	return c.Elicitation != nil && len(c.Elicitation.URL) > 0
}

// Extension returns the settings the client declared for an extension, and
// whether it declared the extension at all. Extensions are off unless the
// client names them on the request.
func (c ClientCapabilities) Extension(id string) (json.RawMessage, bool) {
	settings, ok := c.Extensions[id]
	return settings, ok
}

// ServerCapabilities is what server/discover advertises. A member that is
// present, even as an empty object, means the capability is offered. That is
// why the members are pointers and not booleans.
type ServerCapabilities struct {
	Tools       *ToolsCapability           `json:"tools,omitempty"`
	Resources   *ResourcesCapability       `json:"resources,omitempty"`
	Prompts     *PromptsCapability         `json:"prompts,omitempty"`
	Completions json.RawMessage            `json:"completions,omitempty"`
	Extensions  map[string]json.RawMessage `json:"extensions,omitempty"`
}

// ToolsCapability offers tools/list and tools/call.
type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// ResourcesCapability offers the resources methods. Subscribe means
// resourceSubscriptions on subscriptions/listen. The resources/subscribe RPC is
// gone in this revision.
type ResourcesCapability struct {
	Subscribe   bool `json:"subscribe,omitempty"`
	ListChanged bool `json:"listChanged,omitempty"`
}

// PromptsCapability offers prompts/list and prompts/get.
type PromptsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// RequestMeta is the request _meta object, read once per request.
type RequestMeta struct {
	ProtocolVersion    string
	ClientCapabilities ClientCapabilities
	ClientInfo         *Implementation
	// ProgressToken is a string or a number, kept raw so that it is echoed
	// back exactly as the client sent it.
	ProgressToken json.RawMessage
	// TraceParent, TraceState and Baggage are W3C Trace Context values. A
	// tracer makes TraceParent the parent of the server span.
	TraceParent string
	TraceState  string
	Baggage     string
}

// readRequestMeta reads params._meta. It returns an InvalidParams error when a
// required member is missing or malformed, which the revision answers with
// HTTP 400.
func readRequestMeta(params json.RawMessage) (RequestMeta, *Error) {
	var envelope struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if len(params) == 0 {
		return RequestMeta{}, invalidParams("params._meta is required")
	}
	if err := json.Unmarshal(params, &envelope); err != nil {
		return RequestMeta{}, invalidParams("params must be an object")
	}
	if envelope.Meta == nil {
		return RequestMeta{}, invalidParams("params._meta is required")
	}
	var meta RequestMeta
	version, ok := envelope.Meta[metaProtocolVersion]
	if !ok || json.Unmarshal(version, &meta.ProtocolVersion) != nil || meta.ProtocolVersion == "" {
		return RequestMeta{}, invalidParams("params._meta." + metaProtocolVersion + " is required")
	}
	capabilities, ok := envelope.Meta[metaClientCapabilities]
	if !ok || !isObject(capabilities) || json.Unmarshal(capabilities, &meta.ClientCapabilities) != nil {
		return RequestMeta{}, invalidParams("params._meta." + metaClientCapabilities + " is required")
	}
	if info, ok := envelope.Meta[metaClientInfo]; ok {
		var client Implementation
		if json.Unmarshal(info, &client) != nil {
			return RequestMeta{}, invalidParams("params._meta." + metaClientInfo + " is malformed")
		}
		meta.ClientInfo = &client
	}
	if token, ok := envelope.Meta[metaProgressToken]; ok {
		if !isStringOrNumber(token) {
			return RequestMeta{}, invalidParams("params._meta.progressToken must be a string or a number")
		}
		meta.ProgressToken = token
	}
	meta.TraceParent = metaString(envelope.Meta, metaTraceParent)
	meta.TraceState = metaString(envelope.Meta, metaTraceState)
	meta.Baggage = metaString(envelope.Meta, metaBaggage)
	return meta, nil
}

// metaString reads an optional string member. A member of another type is
// ignored rather than refused: trace context is advisory, and a malformed
// traceparent must not fail the call it describes.
func metaString(meta map[string]json.RawMessage, key string) string {
	var value string
	if raw, ok := meta[key]; ok {
		_ = json.Unmarshal(raw, &value)
	}
	return value
}

// Error is a JSON-RPC error, together with the HTTP status the transport
// answers it with.
//
// The revision names a status for the errors raised before a request reaches
// its handler: 400 for a malformed envelope, a missing _meta, a header
// mismatch, a missing capability or an unsupported version, and 404 for an
// unknown method. An error a handler returns is answered 200, the ordinary
// JSON-RPC answer, unless the handler set Status itself.
type Error struct {
	Code    int
	Message string
	// Data is encoded as the error's data member when it is not nil.
	Data   any
	Status int
	// WWWAuthenticate is the challenge an authorization failure answers with.
	WWWAuthenticate string
}

func (e *Error) Error() string {
	return fmt.Sprintf("mcp error %d: %s", e.Code, e.Message)
}

// InvalidParams is the error for a request whose params a handler cannot
// accept, such as an unknown tool name or a malformed cursor. A tool's own
// argument errors are not protocol errors. They are a CallToolResult with
// isError set.
func InvalidParams(message string) *Error {
	return &Error{Code: CodeInvalidParams, Message: message}
}

// MissingClientCapability is the error for a request that cannot be answered
// without a capability the client did not declare on it. For example, a tool
// that can only answer as a task, called by a client that did not declare the
// tasks extension.
func MissingClientCapability(required ClientCapabilities) *Error {
	return &Error{
		Code:    CodeMissingRequiredClientCapability,
		Message: "a required client capability was not declared on this request",
		Data:    map[string]any{"requiredCapabilities": required},
		Status:  400,
	}
}

func invalidParams(message string) *Error {
	return &Error{Code: CodeInvalidParams, Message: message, Status: 400}
}

func invalidRequest(message string) *Error {
	return &Error{Code: CodeInvalidRequest, Message: message, Status: 400}
}

func parseError() *Error {
	return &Error{Code: CodeParseError, Message: "the body is not JSON", Status: 400}
}

func methodNotFound(method string) *Error {
	return &Error{Code: CodeMethodNotFound, Message: "method not found: " + method, Status: 404}
}

func headerMismatch(message string) *Error {
	return &Error{Code: CodeHeaderMismatch, Message: "Header mismatch: " + message, Status: 400}
}

func unsupportedVersion(requested string) *Error {
	return &Error{
		Code:    CodeUnsupportedProtocolVersion,
		Message: "unsupported protocol version: " + requested,
		Data:    map[string]any{"supported": supportedVersions, "requested": requested},
		Status:  400,
	}
}

func internalError() *Error {
	// The message is fixed on purpose. A handler's own error text may name a
	// table, a path or a secret, and it goes to the server's log, not to the
	// client.
	return &Error{Code: CodeInternalError, Message: "internal error"}
}

func isObject(raw json.RawMessage) bool {
	first := firstByte(raw)
	return first == '{'
}

func isStringOrNumber(raw json.RawMessage) bool {
	first := firstByte(raw)
	return first == '"' || first == '-' || (first >= '0' && first <= '9')
}

// firstByte returns the first byte of a JSON value that is not whitespace, or
// zero when there is none.
func firstByte(raw []byte) byte {
	for _, b := range raw {
		switch b {
		case ' ', '\t', '\n', '\r':
			continue
		default:
			return b
		}
	}
	return 0
}
