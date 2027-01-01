package httpapi

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// LastLog is a log handler that also keeps the newest lines in memory, for
// the administrators' page. Ordinary requests are left out of those.
type LastLog struct {
	slog.Handler
	kept  *keptLines
	attrs []slog.Attr
}

type keptLines struct {
	mu sync.Mutex
	l  []logLine
}

type logLine struct {
	At    time.Time      `json:"at"`
	Level string         `json:"level"`
	Text  string         `json:"text"`
	Data  map[string]any `json:"data,omitempty"`
}

const linesKept = 500

func NewLastLog(h slog.Handler) *LastLog { return &LastLog{Handler: h, kept: &keptLines{}} }

func (h *LastLog) Handle(ctx context.Context, r slog.Record) error {
	line := logLine{r.Time, r.Level.String(), r.Message, map[string]any{}}
	status := int64(0)
	add := func(a slog.Attr) bool {
		v := a.Value.Resolve()
		if a.Key == "status" && v.Kind() == slog.KindInt64 {
			status = v.Int64()
		}
		line.Data[a.Key] = clip(v.String(), 300)
		return true
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(add)
	if r.Message != "http_request" || status >= 500 {
		h.kept.mu.Lock()
		h.kept.l = append(h.kept.l, line)
		if n := len(h.kept.l) - linesKept; n > 0 {
			h.kept.l = append([]logLine{}, h.kept.l[n:]...)
		}
		h.kept.mu.Unlock()
	}
	return h.Handler.Handle(ctx, r)
}

func (h *LastLog) WithAttrs(a []slog.Attr) slog.Handler {
	return &LastLog{h.Handler.WithAttrs(a), h.kept, append(append([]slog.Attr{}, h.attrs...), a...)}
}

func (h *LastLog) WithGroup(name string) slog.Handler {
	return &LastLog{h.Handler.WithGroup(name), h.kept, h.attrs}
}

// lines returns the newest first.
func (h *LastLog) lines() []logLine {
	h.kept.mu.Lock()
	defer h.kept.mu.Unlock()
	out := make([]logLine, 0, len(h.kept.l))
	for i := len(h.kept.l) - 1; i >= 0; i-- {
		out = append(out, h.kept.l[i])
	}
	return out
}
