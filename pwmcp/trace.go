package pwmcp

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/shibukawa/popcornweb/contrib/otel"
	"github.com/shibukawa/popcornweb/contrib/otel/propagation"
	"github.com/shibukawa/popcornweb/contrib/otel/trace"
)

// Tracing follows the OpenTelemetry MCP semantic conventions
// (open-telemetry/semantic-conventions-genai, docs/mcp). They are still in
// Development, so the attribute names are kept to this file, where a renamed
// convention is one edit.
//
// The span's parent is the trace context the client put in params._meta,
// when there is one: the agent's own trace then runs on through the tool
// call, its SQL, and whatever the tool calls next. The trace context of the
// HTTP request is recorded as attributes on the span, because this tracer has
// no span links, which are what the convention asks for.

const (
	attributeMCPMethod       = "mcp.method.name"
	attributeMCPVersion      = "mcp.protocol.version"
	attributeJSONRPCID       = "jsonrpc.request.id"
	attributeGenAIOperation  = "gen_ai.operation.name"
	attributeGenAITool       = "gen_ai.tool.name"
	attributeNetworkTrans    = "network.transport"
	attributeNetworkProtocol = "network.protocol.name"
	attributeErrorType       = "error.type"
	// The framework's own: which operation a bundled call ran, which surface it
	// came through, and which resource template a read matched.
	attributeOperation = "pw.operation.id"
	attributeSurface   = "pw.surface"
	attributeResource  = "pw.resource.id"
	// The HTTP request's trace context, standing in for a span link.
	attributeTransportTrace = "pw.transport.trace_id"
	attributeTransportSpan  = "pw.transport.span_id"
)

// errorTypeOther is the convention's value for an error with no more
// specific type, which is what an isError tool result is.
const errorTypeOther = "_OTHER"

// startSpan opens the server span for one request.
func startSpan(ctx context.Context, call *Call, target string) (context.Context, *trace.Span) {
	ambient := trace.SpanContextFromContext(ctx)
	if call.Meta.TraceParent != "" {
		var states []string
		if call.Meta.TraceState != "" {
			states = []string{call.Meta.TraceState}
		}
		if parent, ok := propagation.SpanContextFromFields([]string{call.Meta.TraceParent}, states); ok {
			ctx = trace.ContextWithSpanContext(ctx, parent)
		}
	}
	name := call.Method
	if target != "" {
		name += " " + target
	}
	attributes := []otel.Attribute{
		otel.String(attributeMCPMethod, call.Method),
		otel.String(attributeMCPVersion, call.Meta.ProtocolVersion),
		otel.String(attributeJSONRPCID, requestID(call.ID)),
		// Streamable HTTP is the only transport this package serves.
		otel.String(attributeNetworkTrans, "tcp"),
		otel.String(attributeNetworkProtocol, "http"),
		otel.String(attributeSurface, "mcp"),
	}
	if call.Method == MethodToolsCall {
		attributes = append(attributes,
			otel.String(attributeGenAIOperation, "execute_tool"),
			otel.String(attributeGenAITool, target))
	}
	if ambient.IsValid() && call.Meta.TraceParent != "" {
		attributes = append(attributes,
			otel.String(attributeTransportTrace, ambient.TraceID()),
			otel.String(attributeTransportSpan, ambient.SpanID()))
	}
	return trace.Start(ctx, name, trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(attributes...))
}

// requestID is the JSON-RPC id as the convention records it: a string id
// without its quotes, a number as written.
func requestID(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

// endSpan closes a request's span, marking a protocol error.
func endSpan(span *trace.Span, failure *Error) {
	if failure != nil {
		span.SetAttributes(otel.String(attributeErrorType, strconv.Itoa(failure.Code)))
		span.SetStatus(trace.StatusError, failure.Message)
	}
	span.End()
}

// markToolError records an isError result on the request's span. It is a
// failed call, not a failed request, so the convention's generic type is
// recorded rather than a protocol code.
func markToolError(ctx context.Context, message string) {
	if span := trace.SpanFromContext(ctx); span != nil {
		span.SetAttributes(otel.String(attributeErrorType, errorTypeOther))
		span.SetStatus(trace.StatusError, message)
	}
}

// setSpanAttributes adds attributes to the request's span, if it has one.
func setSpanAttributes(ctx context.Context, attributes ...otel.Attribute) {
	if span := trace.SpanFromContext(ctx); span != nil {
		span.SetAttributes(attributes...)
	}
}
