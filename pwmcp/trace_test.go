package pwmcp

import (
	"context"
	"sync"
	"testing"

	"github.com/shibukawa/popcornweb/contrib/otel/trace"
)

type recordingExporter struct {
	mu    sync.Mutex
	spans []trace.SpanData
}

func (e *recordingExporter) ExportSpans(_ context.Context, spans []trace.SpanData) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spans = append(e.spans, spans...)
	return nil
}

func recordSpans(t *testing.T) *recordingExporter {
	t.Helper()
	exporter := &recordingExporter{}
	previous := trace.DefaultProvider()
	trace.SetDefaultProvider(trace.NewProvider(trace.NewSimpleProcessor(exporter), trace.WithSampler(trace.AlwaysOn())))
	t.Cleanup(func() { trace.SetDefaultProvider(previous) })
	return exporter
}

func attribute(span trace.SpanData, key string) (string, bool) {
	for _, a := range span.Attributes {
		if a.Key == key {
			value, _ := a.Value.AsString()
			return value, true
		}
	}
	return "", false
}

func lastSpan(t *testing.T, exporter *recordingExporter) trace.SpanData {
	t.Helper()
	exporter.mu.Lock()
	defer exporter.mu.Unlock()
	if len(exporter.spans) == 0 {
		t.Fatal("no span was recorded")
	}
	return exporter.spans[len(exporter.spans)-1]
}

// The convention's server span: named after the method and the tool, kind
// SERVER, with the method, the request id, the version and the tool name.
func TestToolCallSpan(t *testing.T) {
	exporter := recordSpans(t)
	s := bundledServer(t, true, nil)
	request(t, s, MethodToolsCall, `"name":"users.write","arguments":{"action":"invite","args":{"name":"ann"}}`, false)

	span := lastSpan(t, exporter)
	if span.Name != "tools/call users.write" || span.Kind != trace.SpanKindServer {
		t.Errorf("span %q kind %d", span.Name, span.Kind)
	}
	for key, want := range map[string]string{
		attributeMCPMethod:      "tools/call",
		attributeGenAIOperation: "execute_tool",
		attributeGenAITool:      "users.write",
		attributeOperation:      "users.invite", // the bundle member that ran
		attributeJSONRPCID:      "1",
		attributeMCPVersion:     ProtocolVersion,
		attributeNetworkTrans:   "tcp",
		attributeSurface:        "mcp",
	} {
		if got, ok := attribute(span, key); !ok || got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if span.Status == trace.StatusError {
		t.Error("a successful call is marked failed")
	}
}

func TestToolErrorsAreMarked(t *testing.T) {
	exporter := recordSpans(t)
	s := bundledServer(t, true, nil)
	request(t, s, MethodToolsCall, `"name":"users.write","arguments":{"action":"delete"}`, false)
	span := lastSpan(t, exporter)
	if got, _ := attribute(span, attributeErrorType); got != errorTypeOther || span.Status != trace.StatusError {
		t.Errorf("error.type %q status %d", got, span.Status)
	}
}

func TestProtocolErrorsAreMarkedWithTheirCode(t *testing.T) {
	exporter := recordSpans(t)
	s := bundledServer(t, true, nil)
	request(t, s, MethodToolsCall, `"name":"users.nothing"`, false)
	span := lastSpan(t, exporter)
	if got, _ := attribute(span, attributeErrorType); got != "-32602" {
		t.Errorf("error.type %q", got)
	}
}

// A resource read is named by its method, not its URI, and records the
// template it matched.
func TestResourceReadSpan(t *testing.T) {
	exporter := recordSpans(t)
	s := bundledServer(t, true, nil)
	request(t, s, MethodResourcesRead, `"uri":"`+resourceBase+`users/7"`, false)
	span := lastSpan(t, exporter)
	if span.Name != "resources/read" {
		t.Errorf("span name %q", span.Name)
	}
	if got, _ := attribute(span, attributeResource); got != "users.get" {
		t.Errorf("%s = %q", attributeResource, got)
	}
}

// The agent's trace runs on through the call: the _meta traceparent is the
// span's parent.
func TestMetaTraceparentIsTheParent(t *testing.T) {
	exporter := recordSpans(t)
	s := bundledServer(t, true, nil)
	body := `{"jsonrpc":"2.0","id":"r1","method":"tools/list","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{},` +
		`"traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"}}}`
	response := post(t, s, body, headers(HeaderProtocolVersion, ProtocolVersion, HeaderMethod, MethodToolsList))
	if response.Status != 200 {
		t.Fatalf("status %d", response.Status)
	}
	span := lastSpan(t, exporter)
	if span.SpanContext.TraceID() != "4bf92f3577b34da6a3ce929d0e0e4736" || span.ParentSpanID != "00f067aa0ba902b7" {
		t.Errorf("trace %s parent %s", span.SpanContext.TraceID(), span.ParentSpanID)
	}
	if got, _ := attribute(span, attributeJSONRPCID); got != "r1" {
		t.Errorf("a string id is recorded without its quotes: %q", got)
	}
}
