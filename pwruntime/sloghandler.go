package pwruntime

import (
	"context"
	"log/slog"
)

// ContextSlogHandler is a slog.Handler that writes each record through the
// logger of the context it is logged with, so a package that logs with slog,
// such as the MCP server, lands in the request's own log with its trace.
func ContextSlogHandler() slog.Handler { return contextHandler{} }

type contextHandler struct {
	attributes []Attribute
	group      string
}

func (contextHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h contextHandler) Handle(ctx context.Context, record slog.Record) error {
	if ctx == nil {
		ctx = context.Background()
	}
	attributes := append([]Attribute(nil), h.attributes...)
	record.Attrs(func(attr slog.Attr) bool {
		attributes = append(attributes, h.attribute(attr))
		return true
	})
	ReadLogger(ctx).Log(ctx, Level(record.Level), record.Message, attributes...)
	return nil
}

func (h contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := contextHandler{attributes: append([]Attribute(nil), h.attributes...), group: h.group}
	for _, attr := range attrs {
		next.attributes = append(next.attributes, h.attribute(attr))
	}
	return next
}

func (h contextHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := h
	next.group = h.key(name)
	return next
}

func (h contextHandler) key(name string) string {
	if h.group == "" {
		return name
	}
	return h.group + "." + name
}

func (h contextHandler) attribute(attr slog.Attr) Attribute {
	key, value := h.key(attr.Key), attr.Value.Resolve()
	switch value.Kind() {
	case slog.KindBool:
		return Bool(key, value.Bool())
	case slog.KindInt64:
		return Int64(key, value.Int64())
	case slog.KindFloat64:
		return Float64(key, value.Float64())
	case slog.KindString:
		return String(key, value.String())
	}
	return String(key, value.String())
}
