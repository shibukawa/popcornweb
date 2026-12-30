package pwruntime

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"testing"
)

type capturedSink struct {
	mu      sync.Mutex
	records []Record
}

func (s *capturedSink) Emit(_ context.Context, record Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, record)
}

// A record logged with slog reaches the logger of the context it carries.
func TestContextSlogHandler(t *testing.T) {
	sink := &capturedSink{}
	current := derive(context.Background())
	current.Log = NewLogBackend(LevelDebug, sink)
	ctx := WithResources(context.Background(), current)
	logger := slog.New(ContextSlogHandler()).With("component", "mcp").WithGroup("client")
	logger.DebugContext(ctx, "MCP request", "name", "claude-code", "retries", 2, "ok", true)
	if len(sink.records) != 1 {
		t.Fatalf("%d records", len(sink.records))
	}
	record := sink.records[0]
	got := map[string]string{}
	for _, attribute := range record.Attributes {
		value := attribute.Value
		if text, ok := value.AsString(); ok {
			got[string(attribute.Key)] = text
		} else if number, ok := value.AsInt64(); ok {
			got[string(attribute.Key)] = strconv.FormatInt(number, 10)
		} else if flag, ok := value.AsBool(); ok {
			got[string(attribute.Key)] = strconv.FormatBool(flag)
		}
	}
	if record.Message != "MCP request" || record.Level != LevelDebug || got["component"] != "mcp" ||
		got["client.name"] != "claude-code" || got["client.retries"] != "2" || got["client.ok"] != "true" {
		t.Errorf("%+v %v", record, got)
	}
}
