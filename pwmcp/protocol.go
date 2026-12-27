// Package pwmcp speaks the Model Context Protocol on the server side.
//
// It owns the JSON-RPC envelope of MCP revision 2026-07-28 and nothing above
// it. That means the per-request _meta, the error codes, the header checks the
// Streamable HTTP transport requires, and server/discover. What a tool or a
// resource is, and who may call it, are decided elsewhere and reach this
// package as handlers.
//
// The core is transport-neutral. Serve takes the method, the headers and the
// body, and returns a status, headers and a body. So net/http and fasthttp each
// add only the few lines that read a request and write a response. This is the
// same split pwruntime uses, for the same reason: the two transports must
// enforce one protocol, not two that happen to agree today.
//
// The revision is stateless. There is no initialize handshake and no session.
// Every request carries its protocol version and the client's capabilities in
// params._meta, and nothing is carried from one request to the next. A server
// built on this package therefore needs no session store and runs unchanged
// behind a load balancer or on a serverless platform.
//
// Clients of the 2025 revisions are answered too (legacy.go): initialize, ping,
// and the same methods without the per-request _meta. That path stays
// stateless as well, by carrying what the client declared in the session ID.
package pwmcp

// ProtocolVersion is the revision this package implements.
// docs/design/mcp-spec-baseline.md section 1 records what was read of it.
const ProtocolVersion = "2026-07-28"

// supportedVersions is what server/discover advertises, and what an
// UnsupportedProtocolVersion error lists: the revisions without a handshake.
// The 2025 revisions, answered through initialize, are legacyVersions.
var supportedVersions = []string{ProtocolVersion}

// The keys of the request and result _meta objects. The spec reserves the
// io.modelcontextprotocol/ prefix for these. The trace-context keys are
// unprefixed, as W3C Trace Context and SEP-414 write them.
const (
	metaProtocolVersion    = "io.modelcontextprotocol/protocolVersion"
	metaClientCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaClientInfo         = "io.modelcontextprotocol/clientInfo"
	metaServerInfo         = "io.modelcontextprotocol/serverInfo"
	metaProgressToken      = "progressToken"
	metaTraceParent        = "traceparent"
	metaTraceState         = "tracestate"
	metaBaggage            = "baggage"
)

// Methods this package knows by name. Discover is answered here. The others
// are named so that the header check knows which of them carry an Mcp-Name.
const (
	MethodDiscover              = "server/discover"
	MethodToolsList             = "tools/list"
	MethodToolsCall             = "tools/call"
	MethodResourcesList         = "resources/list"
	MethodResourceTemplatesList = "resources/templates/list"
	MethodResourcesRead         = "resources/read"
	MethodPromptsGet            = "prompts/get"
)

// The request headers the Streamable HTTP transport requires. The names are
// matched case-insensitively by every transport. The values are compared
// exactly, after the base64 sentinel is decoded.
const (
	HeaderProtocolVersion = "MCP-Protocol-Version"
	HeaderMethod          = "Mcp-Method"
	HeaderName            = "Mcp-Name"
)

// JSON-RPC and MCP error codes. The spec reserves -32020 to -32099 for MCP. It
// forbids emitting -32002 and -32042, so neither appears here.
const (
	CodeParseError                      = -32700
	CodeInvalidRequest                  = -32600
	CodeMethodNotFound                  = -32601
	CodeInvalidParams                   = -32602
	CodeInternalError                   = -32603
	CodeHeaderMismatch                  = -32020
	CodeMissingRequiredClientCapability = -32021
	CodeUnsupportedProtocolVersion      = -32022
)

// ResultType values. Every result of this revision carries one. A client
// treats an unrecognized value as invalid, so a server sends only the values
// the revision defines, or that an extension it advertised defines.
const (
	ResultComplete      = "complete"
	ResultInputRequired = "input_required"
)

// CacheScope says who may reuse a cacheable result.
type CacheScope string

const (
	// CachePublic results hold nothing user-specific. Any client or
	// intermediary may share them across authorization contexts.
	CachePublic CacheScope = "public"
	// CachePrivate results may be reused only under the same authorization
	// context. A different access token needs a different cache.
	CachePrivate CacheScope = "private"
)
