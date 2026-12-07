package applog

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

func sprint(v any) string { return fmt.Sprintf("%v", v) }

// Handler forwards every record to the inner handler and additionally
// hands records of level WARN and above to the Sink (never blocking, never
// logging itself).
type Handler struct {
	inner  slog.Handler
	sink   *Sink
	pre    map[string]any // attrs set by WithAttrs, already prefixed by their groups
	groups []string
}

// NewHandler wraps inner.
func NewHandler(inner slog.Handler, sink *Sink) *Handler {
	return &Handler{inner: inner, sink: sink}
}

func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelWarn || h.inner.Enabled(ctx, l)
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	var err error
	if h.inner.Enabled(ctx, r.Level) {
		err = h.inner.Handle(ctx, r)
	}
	if r.Level >= slog.LevelWarn && h.sink != nil {
		h.sink.Enqueue(h.capture(r))
	}
	return err
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	n := h.clone()
	n.inner = h.inner.WithAttrs(attrs)
	for _, a := range attrs {
		flatten(n.pre, h.prefix(), a)
	}
	return n
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	n := h.clone()
	n.inner = h.inner.WithGroup(name)
	n.groups = append(n.groups, name)
	return n
}

func (h *Handler) clone() *Handler {
	n := &Handler{inner: h.inner, sink: h.sink, pre: make(map[string]any, len(h.pre)+4)}
	for k, v := range h.pre {
		n.pre[k] = v
	}
	n.groups = append([]string(nil), h.groups...)
	return n
}

func (h *Handler) prefix() string {
	if len(h.groups) == 0 {
		return ""
	}
	return strings.Join(h.groups, ".") + "."
}

// capture turns a record into a log entry (source core, or plugin when the
// record carries a "plugin" attribute).
func (h *Handler) capture(r slog.Record) Entry {
	attrs := make(map[string]any, len(h.pre)+r.NumAttrs())
	for k, v := range h.pre {
		attrs[k] = v
	}
	p := h.prefix()
	r.Attrs(func(a slog.Attr) bool {
		flatten(attrs, p, a)
		return true
	})
	e := Entry{Time: r.Time, Level: LevelWarn, Source: SourceCore, Message: r.Message}
	if r.Time.IsZero() {
		e.Time = time.Now()
	}
	if r.Level >= slog.LevelError {
		e.Level = LevelError
	}
	if id, ok := attrs["plugin"].(string); ok && id != "" {
		e.Source = SourcePlugin
		e.PluginID = id
		delete(attrs, "plugin")
		e.Message = strings.TrimPrefix(e.Message, "plugin: ")
	}
	e.Attrs = attrs
	return e
}

// flatten stores a (resolved, groups joined with dots) in dst.
func flatten(dst map[string]any, prefix string, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, g := range v.Group() {
			flatten(dst, p, g)
		}
		return
	}
	if a.Key == "" {
		return
	}
	key := prefix + a.Key
	switch v.Kind() {
	case slog.KindString:
		dst[key] = v.String()
	case slog.KindInt64:
		dst[key] = v.Int64()
	case slog.KindUint64:
		dst[key] = v.Uint64()
	case slog.KindFloat64:
		dst[key] = v.Float64()
	case slog.KindBool:
		dst[key] = v.Bool()
	case slog.KindDuration:
		dst[key] = v.Duration().String()
	case slog.KindTime:
		dst[key] = v.Time().UTC().Format(time.RFC3339Nano)
	default:
		switch x := v.Any().(type) {
		case error:
			dst[key] = x.Error()
		case nil:
			dst[key] = nil
		default:
			dst[key] = fmt.Sprintf("%+v", x)
		}
	}
}
