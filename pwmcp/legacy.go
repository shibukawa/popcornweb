package pwmcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
)

// The 2025 revisions of MCP open with an initialize handshake, carry the
// protocol version in a header, and tell the server the client's capabilities
// once, in initialize, rather than on every request. Hosts in use today speak
// them, so the endpoint answers them too, beside the 2026-07-28 revision this
// package is built around.
//
// It stays stateless. The capabilities a client declared in initialize are
// written into the session ID the server returns, which the client echoes on
// every later request, so any instance of the application can read them back.
// The ID is the client's own declaration and grants nothing: a client that
// alters it only changes what it is shown, as a different declaration in
// initialize would.

// legacyVersions are the 2025 revisions answered, newest first. initialize
// settles on the client's version when it is one of them, and on the newest
// otherwise, as the handshake prescribes.
var legacyVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// legacyDefaultVersion is assumed for a request that names no version, which
// is what a 2025-03-26 client sends.
const legacyDefaultVersion = "2025-03-26"

const (
	// MethodInitialize opens a 2025 session.
	MethodInitialize = "initialize"
	// MethodPing is the 2025 liveness check.
	MethodPing = "ping"
	// HeaderSessionID carries the session a 2025 initialize returned.
	HeaderSessionID = "Mcp-Session-Id"
	// sessionPrefix marks a session ID this package wrote, and its format.
	sessionPrefix = "pw1."
)

// isLegacy reports whether a request is of a 2025 revision: initialize, or a
// request whose params carry no protocol version while its header names no
// 2026 revision. A 2026 request that forgot its _meta still names its
// revision in the header, and is refused as one.
func isLegacy(method string, params json.RawMessage, header func(string) string) bool {
	if method == MethodInitialize {
		return true
	}
	if supported(headerValue(header, HeaderProtocolVersion)) {
		return false
	}
	var envelope struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(params, &envelope)
	_, carriesVersion := envelope.Meta[metaProtocolVersion]
	return !carriesVersion
}

func headerValue(header func(string) string, name string) string {
	value, _ := decodeHeaderValue(header(name))
	return value
}

// legacySession is what a session ID holds: the version initialize settled on
// and the capabilities the client declared.
type legacySession struct {
	Version      string             `json:"v"`
	Capabilities ClientCapabilities `json:"c"`
}

func encodeSession(session legacySession) string {
	data, _ := json.Marshal(session)
	return sessionPrefix + base64.RawURLEncoding.EncodeToString(data)
}

// decodeSession reads a session ID. One that is absent or not this package's
// is a session with no declared capabilities.
func decodeSession(id string) legacySession {
	encoded, ok := strings.CutPrefix(id, sessionPrefix)
	if !ok {
		return legacySession{}
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return legacySession{}
	}
	var session legacySession
	if json.Unmarshal(data, &session) != nil {
		return legacySession{}
	}
	return session
}

// serveLegacy answers one request of a 2025 revision. The envelope has been
// read and checked already.
func (s *Server) serveLegacy(ctx context.Context, header func(string) string, id json.RawMessage, method string, params json.RawMessage) Response {
	if method == MethodInitialize {
		return s.initialize(ctx, id, params)
	}
	session := decodeSession(header(HeaderSessionID))
	version := headerValue(header, HeaderProtocolVersion)
	switch {
	case version == "":
		version = session.Version
		if version == "" {
			version = legacyDefaultVersion
		}
	case !slices.Contains(legacyVersions, version):
		return errorResponse(id, unsupportedLegacyVersion(version))
	}
	if method == MethodPing {
		return resultResponse(id, json.RawMessage(`{}`))
	}
	handler, ok := s.handlers[method]
	if !ok || method == MethodDiscover {
		return errorResponse(id, methodNotFound(method))
	}
	if len(params) == 0 || string(params) == "null" {
		// A 2025 request may leave out params; the handlers read an object.
		params = json.RawMessage(`{}`)
	}
	call := &Call{Method: method, ID: id, Params: params, Meta: RequestMeta{
		ProtocolVersion: version, ClientCapabilities: session.Capabilities,
	}}
	ctx, span := startSpan(ctx, call, spanTarget(call))
	result, err := s.invoke(ctx, handler, call)
	endSpan(span, err)
	if err != nil {
		return errorResponse(id, err)
	}
	return resultResponse(id, legacyResult(result))
}

// initialize answers the 2025 handshake, and returns the session ID that
// carries what the client declared.
func (s *Server) initialize(ctx context.Context, id json.RawMessage, params json.RawMessage) Response {
	var request struct {
		ProtocolVersion string             `json:"protocolVersion"`
		Capabilities    ClientCapabilities `json:"capabilities"`
		ClientInfo      Implementation     `json:"clientInfo"`
	}
	if len(params) > 0 && json.Unmarshal(params, &request) != nil {
		return errorResponse(id, invalidParams("params must be an initialize request"))
	}
	version := legacyVersions[0]
	if slices.Contains(legacyVersions, request.ProtocolVersion) {
		version = request.ProtocolVersion
	}
	// Which client connected, and on what terms, is what an interoperability
	// problem is first diagnosed from.
	s.logger.InfoContext(ctx, "MCP client initialized",
		"client_name", request.ClientInfo.Name, "client_version", request.ClientInfo.Version,
		"requested_version", request.ProtocolVersion, "protocol_version", version)
	result, err := json.Marshal(struct {
		ProtocolVersion string             `json:"protocolVersion"`
		Capabilities    ServerCapabilities `json:"capabilities"`
		ServerInfo      Implementation     `json:"serverInfo"`
		Instructions    string             `json:"instructions,omitempty"`
	}{version, s.capabilities, s.info, s.instructions})
	if err != nil {
		return errorResponse(id, internalError())
	}
	response := resultResponse(id, result)
	response.SessionID = encodeSession(legacySession{Version: version, Capabilities: request.Capabilities})
	return response
}

// legacyResult removes what only the 2026 revision defines: resultType, the
// cache hints, and the serverInfo member of _meta, which a 2025 client learned
// from initialize. What a handler put in _meta itself, such as the page an MCP
// App shows, stays.
func legacyResult(result json.RawMessage) json.RawMessage {
	var members map[string]json.RawMessage
	if json.Unmarshal(result, &members) != nil {
		return result
	}
	delete(members, "resultType")
	delete(members, "ttlMs")
	delete(members, "cacheScope")
	if raw, ok := members["_meta"]; ok {
		var meta map[string]json.RawMessage
		if json.Unmarshal(raw, &meta) == nil {
			delete(meta, metaServerInfo)
			if len(meta) == 0 {
				delete(members, "_meta")
			} else {
				members["_meta"], _ = json.Marshal(meta)
			}
		}
	}
	out, err := json.Marshal(members)
	if err != nil {
		return result
	}
	return out
}

func unsupportedLegacyVersion(requested string) *Error {
	return &Error{
		Code:    CodeInvalidRequest,
		Message: "unsupported protocol version: " + requested,
		Data:    map[string]any{"supported": append(append([]string{}, legacyVersions...), supportedVersions...), "requested": requested},
		Status:  400,
	}
}
