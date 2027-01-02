package pwmcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"time"
)

// Handler answers one method. It returns the result object as JSON. The
// server fills in resultType and the serverInfo member of _meta when the
// handler left them out. A handler that wants a JSON-RPC error returns an
// *Error. Any other error is logged and answered as a generic internal error.
type Handler func(ctx context.Context, call *Call) (json.RawMessage, error)

// Call is one request as a handler sees it.
type Call struct {
	Method string
	// ID is the request id exactly as the client sent it, a string or a number.
	ID json.RawMessage
	// Params is the whole params object, _meta included.
	Params json.RawMessage
	Meta   RequestMeta
}

// DecodeParams decodes the params object into v. A params object that does
// not fit is the caller's error, so it is reported as InvalidParams.
func (c *Call) DecodeParams(v any) error {
	if err := json.Unmarshal(c.Params, v); err != nil {
		return InvalidParams("params do not match " + c.Method)
	}
	return nil
}

// Server dispatches MCP requests to handlers. Build one with NewServer, add
// handlers with Route, and only then serve. The handler table is read without
// a lock, so it must not change while requests are served.
type Server struct {
	info          Implementation
	instructions  string
	capabilities  ServerCapabilities
	discoverTTL   time.Duration
	discoverScope CacheScope
	handlers      map[string]Handler
	logger        *slog.Logger
}

// Option configures a Server.
type Option func(*Server)

// WithInstructions sets the instructions member of server/discover. It is the
// text a host may give the model about how to use this server.
func WithInstructions(text string) Option {
	return func(s *Server) { s.instructions = text }
}

// WithCapabilities sets what server/discover advertises. The server does not
// derive this from its routes, because a capability can carry flags such as
// listChanged that a route table cannot know.
func WithCapabilities(capabilities ServerCapabilities) Option {
	return func(s *Server) { s.capabilities = capabilities }
}

// WithDiscoverCache sets the ttlMs and cacheScope of server/discover. The
// default is a TTL of zero, which tells the client to treat the answer as
// already stale. That is right during development, where every build may
// change the answer. A production build, whose capabilities are fixed for the
// life of the binary, can safely pass an hour.
func WithDiscoverCache(ttl time.Duration, scope CacheScope) Option {
	return func(s *Server) {
		s.discoverTTL = ttl
		s.discoverScope = scope
	}
}

// WithLogger sets where handler failures are logged. The default is
// slog.Default.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Server) { s.logger = logger }
}

// NewServer builds a server that answers server/discover with info.
func NewServer(info Implementation, options ...Option) *Server {
	s := &Server{
		info:          info,
		discoverScope: CachePublic,
		handlers:      make(map[string]Handler),
		logger:        slog.Default(),
	}
	for _, option := range options {
		option(s)
	}
	s.handlers[MethodDiscover] = s.discover
	return s
}

// Route sets the handler of a method. server/discover is the server's own,
// and routing it is a programming error.
func (s *Server) Route(method string, handler Handler) {
	if method == MethodDiscover {
		panic("pwmcp: server/discover is answered by the server itself")
	}
	s.handlers[method] = handler
}

// Request is an HTTP request as the transport-neutral core needs it.
type Request struct {
	// Method is the HTTP method.
	Method string
	// Header returns the first value of a request header, matched
	// case-insensitively. A transport passes its own lookup.
	Header func(name string) string
	Body   []byte
}

// Response is what the transport writes back. A zero-length Body is written
// as no body at all.
type Response struct {
	Status      int
	ContentType string
	// Allow is set on a 405.
	Allow string
	// WWWAuthenticate is set on a 401 or 403 from a protected endpoint.
	// Such an answer is also never cached.
	WWWAuthenticate string
	// AllowAnyOrigin marks a public document a browser-based client may read
	// from any origin, as the protected-resource metadata is.
	AllowAnyOrigin bool
	// CacheControl, when set, is written as Cache-Control.
	CacheControl string
	// SessionID, when set, is written as Mcp-Session-Id: the session a 2025
	// initialize opened.
	SessionID string
	// RetryAfter, when set, is written as Retry-After.
	RetryAfter string
	// Location, when set, is written as Location: where a 303 sends the
	// browser.
	Location string
	Body     []byte
}

// Serve answers one POST to the MCP endpoint.
//
// The checks run in the order the revision implies:
//  1. the HTTP method
//  2. the JSON body
//  3. the envelope
//  4. a notification is accepted here
//  5. params._meta
//  6. the protocol version
//  7. the headers against the body
//  8. the method
//
// Each failure is answered with the status the revision names for it.
func (s *Server) Serve(ctx context.Context, request Request) Response {
	if request.Method != "POST" {
		// The revision has no GET stream and no session to DELETE.
		return Response{Status: 405, Allow: "POST"}
	}
	header := request.Header
	if header == nil {
		header = func(string) string { return "" }
	}

	if first := firstByte(request.Body); first == '[' {
		return errorResponse(nil, invalidRequest("batches are not part of this protocol"))
	} else if first != '{' {
		if json.Valid(request.Body) {
			return errorResponse(nil, invalidRequest("the body must be a JSON-RPC request object"))
		}
		return errorResponse(nil, parseError())
	}
	var envelope struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(request.Body, &envelope); err != nil {
		if json.Valid(request.Body) {
			return errorResponse(nil, invalidRequest("the request object is malformed"))
		}
		return errorResponse(nil, parseError())
	}
	if envelope.JSONRPC != "2.0" {
		return errorResponse(validID(envelope.ID), invalidRequest(`jsonrpc must be "2.0"`))
	}
	if envelope.Method == "" {
		return errorResponse(validID(envelope.ID), invalidRequest("method is required"))
	}
	if envelope.ID == nil {
		// A notification. This revision defines none that a client sends
		// over HTTP, so accepting means acknowledging and doing nothing.
		return Response{Status: 202}
	}
	if !isStringOrNumber(envelope.ID) {
		return errorResponse(nil, invalidRequest("id must be a string or a number"))
	}
	if isLegacy(envelope.Method, envelope.Params, header) {
		return s.serveLegacy(ctx, header, envelope.ID, envelope.Method, envelope.Params)
	}

	meta, metaErr := readRequestMeta(envelope.Params)
	if metaErr != nil {
		return errorResponse(envelope.ID, metaErr)
	}
	if !supported(meta.ProtocolVersion) {
		s.logger.InfoContext(ctx, "MCP request of an unsupported protocol version",
			"method", envelope.Method, "protocol_version", meta.ProtocolVersion)
		return errorResponse(envelope.ID, unsupportedVersion(meta.ProtocolVersion))
	}
	s.logRequest(ctx, envelope.Method, meta)
	if err := checkHeaders(header, envelope.Method, envelope.Params, meta.ProtocolVersion); err != nil {
		return errorResponse(envelope.ID, err)
	}

	handler, ok := s.handlers[envelope.Method]
	if !ok {
		return errorResponse(envelope.ID, methodNotFound(envelope.Method))
	}
	call := &Call{Method: envelope.Method, ID: envelope.ID, Params: envelope.Params, Meta: meta}
	ctx, span := startSpan(ctx, call, spanTarget(call))
	result, err := s.invoke(ctx, handler, call)
	endSpan(span, err)
	if err != nil {
		return errorResponse(envelope.ID, err)
	}
	return resultResponse(envelope.ID, result)
}

// spanTarget is the name a request's span carries after its method: the tool
// for tools/call. A resource read is not named by its URI, which would make
// as many span names as there are rows. The handler records the template it
// matched instead.
func spanTarget(call *Call) string {
	if call.Method != MethodToolsCall {
		return ""
	}
	var params struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(call.Params, &params)
	return params.Name
}

// invoke runs a handler and turns its failure into an *Error. A panic is
// recovered and answered like any other internal failure. One bad handler
// must not take down the endpoint.
func (s *Server) invoke(ctx context.Context, handler Handler, call *Call) (result json.RawMessage, failure *Error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logger.ErrorContext(ctx, "mcp handler panicked", "method", call.Method, "panic", recovered)
			result, failure = nil, internalError()
		}
	}()
	raw, err := handler(ctx, call)
	if err != nil {
		if protocolErr, ok := err.(*Error); ok {
			return nil, protocolErr
		}
		s.logger.ErrorContext(ctx, "mcp handler failed", "method", call.Method, "error", err)
		return nil, internalError()
	}
	finished, err := s.finishResult(raw)
	if err != nil {
		s.logger.ErrorContext(ctx, "mcp handler returned a result that is not an object", "method", call.Method)
		return nil, internalError()
	}
	return finished, nil
}

// finishResult fills in the two members every result of this revision
// carries. resultType defaults to "complete". The serverInfo member of _meta
// is added, alongside anything the handler put in _meta itself. Neither
// overwrites a value the handler set.
func (s *Server) finishResult(raw json.RawMessage) (json.RawMessage, error) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil || members == nil {
		return nil, errNotObject
	}
	if _, ok := members["resultType"]; !ok {
		members["resultType"] = json.RawMessage(`"` + ResultComplete + `"`)
	}
	var meta map[string]json.RawMessage
	if existing, ok := members["_meta"]; ok {
		if err := json.Unmarshal(existing, &meta); err != nil {
			return nil, errNotObject
		}
	}
	if meta == nil {
		meta = make(map[string]json.RawMessage, 1)
	}
	if _, ok := meta[metaServerInfo]; !ok {
		info, err := json.Marshal(s.info)
		if err != nil {
			return nil, err
		}
		meta[metaServerInfo] = info
	}
	encodedMeta, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	members["_meta"] = encodedMeta
	return json.Marshal(members)
}

// discover answers server/discover. The capabilities are those the server was
// built with. They are the same for every caller, which is why the default
// scope is public.
func (s *Server) discover(context.Context, *Call) (json.RawMessage, error) {
	return json.Marshal(struct {
		ResultType        string             `json:"resultType"`
		SupportedVersions []string           `json:"supportedVersions"`
		Capabilities      ServerCapabilities `json:"capabilities"`
		Instructions      string             `json:"instructions,omitempty"`
		TTLMs             int64              `json:"ttlMs"`
		CacheScope        CacheScope         `json:"cacheScope"`
	}{
		ResultType:        ResultComplete,
		SupportedVersions: supportedVersions,
		Capabilities:      s.capabilities,
		Instructions:      s.instructions,
		TTLMs:             s.discoverTTL.Milliseconds(),
		CacheScope:        s.discoverScope,
	})
}

// checkHeaders compares the transport headers with the body. The revision
// requires MCP-Protocol-Version and Mcp-Method on every request, and Mcp-Name
// on the methods that address one tool, prompt or resource. A missing header
// and a header that disagrees with the body are the same error. Either way,
// an intermediary that routes on the header would see a different request
// from the one the server executes.
func checkHeaders(header func(string) string, method string, params json.RawMessage, version string) *Error {
	if err := compareHeader(header, HeaderProtocolVersion, version); err != nil {
		return err
	}
	if err := compareHeader(header, HeaderMethod, method); err != nil {
		return err
	}
	var nameMember string
	switch method {
	case MethodToolsCall, MethodPromptsGet:
		nameMember = "name"
	case MethodResourcesRead:
		nameMember = "uri"
	default:
		return nil
	}
	var addressed map[string]json.RawMessage
	_ = json.Unmarshal(params, &addressed)
	var name string
	if raw, ok := addressed[nameMember]; !ok || json.Unmarshal(raw, &name) != nil || name == "" {
		return invalidParams("params." + nameMember + " is required")
	}
	return compareHeader(header, HeaderName, name)
}

func compareHeader(header func(string) string, name, want string) *Error {
	raw := header(name)
	if raw == "" {
		return headerMismatch("the " + name + " header is required")
	}
	got, ok := decodeHeaderValue(raw)
	if !ok {
		return headerMismatch("the " + name + " header is malformed")
	}
	if got != want {
		return headerMismatch(name + " header value '" + got + "' does not match body value '" + want + "'")
	}
	return nil
}

// decodeHeaderValue undoes the encoding the transport uses for a value that
// is not safe ASCII: =?base64?<value>?=, with the sentinel in lower case.
func decodeHeaderValue(raw string) (string, bool) {
	const prefix, suffix = "=?base64?", "?="
	if !strings.HasPrefix(raw, prefix) {
		return raw, true
	}
	if !strings.HasSuffix(raw, suffix) || len(raw) < len(prefix)+len(suffix) {
		return "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(raw[len(prefix) : len(raw)-len(suffix)])
	if err != nil {
		return "", false
	}
	return string(decoded), true
}

func supported(version string) bool {
	for _, candidate := range supportedVersions {
		if candidate == version {
			return true
		}
	}
	return false
}

// validID returns the id when it is one the error may echo, and nil
// otherwise.
func validID(id json.RawMessage) json.RawMessage {
	if isStringOrNumber(id) {
		return id
	}
	return nil
}

type resultError string

func (e resultError) Error() string { return string(e) }

const errNotObject = resultError("result is not a JSON object")

func resultResponse(id json.RawMessage, result json.RawMessage) Response {
	body, err := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  json.RawMessage `json:"result"`
	}{"2.0", id, result})
	if err != nil {
		return errorResponse(id, internalError())
	}
	return Response{Status: 200, ContentType: "application/json", Body: body}
}

func errorResponse(id json.RawMessage, failure *Error) Response {
	type wireError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data,omitempty"`
	}
	body, err := json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Error   wireError       `json:"error"`
	}{"2.0", id, wireError{failure.Code, failure.Message, failure.Data}})
	if err != nil {
		body = []byte(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"internal error"}}`)
	}
	status := failure.Status
	if status == 0 {
		status = 200
	}
	return Response{Status: status, ContentType: "application/json", Body: body, WWWAuthenticate: failure.WWWAuthenticate}
}

// logRequest records, at debug level, which client sent a request of the
// stateless revision and on which version, since no handshake records it.
func (s *Server) logRequest(ctx context.Context, method string, meta RequestMeta) {
	client := Implementation{}
	if meta.ClientInfo != nil {
		client = *meta.ClientInfo
	}
	s.logger.DebugContext(ctx, "MCP request", "method", method, "protocol_version", meta.ProtocolVersion,
		"client_name", client.Name, "client_version", client.Version)
}
