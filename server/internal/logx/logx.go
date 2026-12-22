// Package logx is the server's slog handler. It prints one line per record,
//
//	2026-01-31T12:00:00.000Z INFO  [queue] message key=value
//
// or, with LOG_FORMAT=json, one JSON object per line with ts, level, scope
// and msg first. The "scope" attribute names the subsystem; create scoped
// loggers with logger.With("scope", "queue").
package logx

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elster-works/funkbild/server/internal/jsonx"
)

const timeLayout = "2006-01-02T15:04:05.000Z"

// New builds the process logger. INFO goes to stdout, WARN and ERROR to
// stderr.
//
// INFO lines, the access log among them, are buffered and written at most
// flushDelay later, or as soon as flushSize bytes are waiting: one write per
// request was a measurable share of the CPU a request costs. A WARN or ERROR
// line first writes out the INFO lines before it, so the two streams stay in
// order where they are collected together. Call Flush before the process
// exits.
func New(jsonFormat bool) *slog.Logger {
	return slog.New(&handler{
		json: jsonFormat,
		out:  &output{out: os.Stdout, errOut: os.Stderr, buffered: true},
	})
}

// NewWriter builds a logger that writes every level to w unbuffered, for
// tests.
func NewWriter(w io.Writer, jsonFormat bool) *slog.Logger {
	return slog.New(&handler{json: jsonFormat, out: &output{out: w, errOut: w}})
}

// Discard drops every record.
func Discard() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

// Flush writes out the INFO lines a logger from New is still holding. It
// does nothing for other loggers.
func Flush(log *slog.Logger) {
	if h, ok := log.Handler().(*handler); ok {
		h.out.flush()
	}
}

const (
	flushDelay = 100 * time.Millisecond
	flushSize  = 32 << 10
)

// output is the destination a logger shares with every logger derived from
// it.
type output struct {
	mu       sync.Mutex
	out      io.Writer
	errOut   io.Writer
	buffered bool
	pending  []byte
	timer    *time.Timer
	armed    bool
}

func (o *output) write(line []byte, toErr bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if toErr {
		err := o.flushLocked()
		if _, werr := o.errOut.Write(line); werr != nil {
			err = werr
		}
		return err
	}
	if !o.buffered {
		_, err := o.out.Write(line)
		return err
	}
	o.pending = append(o.pending, line...)
	if len(o.pending) >= flushSize {
		return o.flushLocked()
	}
	if !o.armed {
		o.armed = true
		if o.timer == nil {
			o.timer = time.AfterFunc(flushDelay, o.flush)
		} else {
			o.timer.Reset(flushDelay)
		}
	}
	return nil
}

func (o *output) flush() {
	o.mu.Lock()
	o.flushLocked() //nolint:errcheck // nowhere to report a failed log write
	o.mu.Unlock()
}

func (o *output) flushLocked() error {
	if len(o.pending) == 0 {
		return nil
	}
	_, err := o.out.Write(o.pending)
	if cap(o.pending) > 4*flushSize {
		o.pending = nil // one huge line; do not keep its buffer
	} else {
		o.pending = o.pending[:0]
	}
	if o.armed {
		o.armed = false
		o.timer.Stop()
	}
	return err
}

type handler struct {
	json  bool
	out   *output
	scope string
	attrs []slog.Attr
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := *h
	clone.attrs = append([]slog.Attr{}, h.attrs...)
	for _, attr := range attrs {
		if attr.Key == "scope" {
			clone.scope = attr.Value.String()
			continue
		}
		clone.attrs = append(clone.attrs, attr)
	}
	return &clone
}

// WithGroup is not used by the server; groups are flattened.
func (h *handler) WithGroup(string) slog.Handler { return h }

func levelName(level slog.Level) string {
	switch {
	case level >= slog.LevelError:
		return "ERROR"
	case level >= slog.LevelWarn:
		return "WARN"
	}
	return "INFO"
}

// lineBuffers recycles formatted lines; the access log formats one per
// request.
var lineBuffers = sync.Pool{New: func() any {
	b := make([]byte, 0, 256)
	return &b
}}

// Lines longer than this (stack traces) are not pooled.
const maxPooledLine = 16 << 10

func (h *handler) Handle(_ context.Context, record slog.Record) error {
	scope := h.scope
	// Records carry a handful of attributes; a fixed array keeps the usual
	// case off the heap.
	var local [16]slog.Attr
	attrs := append(local[:0], h.attrs...)
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "scope" {
			scope = attr.Value.String()
		} else {
			attrs = append(attrs, attr)
		}
		return true
	})

	timestamp := record.Time
	if timestamp.IsZero() {
		timestamp = time.Now()
	}
	level := levelName(record.Level)

	// The access log carries its fields as attributes and no message; render
	// it as "GET /path 200 12ms" like every other line a human reads.
	var message []byte
	var scratch [128]byte
	if record.Message == "" && scope == "http" {
		message, attrs = accessLine(scratch[:0], attrs)
	} else {
		message = append(scratch[:0], record.Message...)
	}

	bufp := lineBuffers.Get().(*[]byte)
	line := (*bufp)[:0]
	if h.json {
		line = jsonLine(line, timestamp, level, scope, message, attrs)
	} else {
		line = textLine(line, timestamp, level, scope, message, attrs)
	}

	err := h.out.write(line, record.Level >= slog.LevelWarn)
	if cap(line) <= maxPooledLine {
		*bufp = line
		lineBuffers.Put(bufp)
	}
	return err
}

// accessLine appends "METHOD path status msms" to dst and removes those four
// attributes from attrs, in place.
func accessLine(dst []byte, attrs []slog.Attr) ([]byte, []slog.Attr) {
	var method, path, status, ms slog.Value
	rest := attrs[:0]
	for _, attr := range attrs {
		switch attr.Key {
		case "method":
			method = attr.Value
		case "path":
			path = attr.Value
		case "status":
			status = attr.Value
		case "ms":
			ms = attr.Value
		default:
			rest = append(rest, attr)
		}
	}
	dst = appendValueText(dst, method)
	dst = append(dst, ' ')
	dst = appendValueText(dst, path)
	dst = append(dst, ' ')
	dst = appendValueText(dst, status)
	dst = append(dst, ' ')
	dst = appendValueText(dst, ms)
	dst = append(dst, "ms"...)
	return dst, rest
}

// appendValueText appends what attrText returns, without the intermediate
// string for the kinds the access log uses.
func appendValueText(dst []byte, value slog.Value) []byte {
	value = value.Resolve()
	switch value.Kind() {
	case slog.KindString:
		return append(dst, value.String()...)
	case slog.KindInt64:
		return strconv.AppendInt(dst, value.Int64(), 10)
	}
	return append(dst, attrText(value)...)
}

func attrText(value slog.Value) string {
	value = value.Resolve()
	switch value.Kind() {
	case slog.KindString:
		return value.String()
	case slog.KindAny:
		if err, ok := value.Any().(error); ok {
			return err.Error()
		}
		return fmt.Sprintf("%+v", value.Any())
	default:
		return value.String()
	}
}

func textLine(buf []byte, timestamp time.Time, level, scope string, message []byte, attrs []slog.Attr) []byte {
	buf = timestamp.UTC().AppendFormat(buf, timeLayout)
	buf = append(buf, ' ')
	buf = append(buf, level...)
	for i := len(level); i < 5; i++ {
		buf = append(buf, ' ')
	}
	if scope != "" {
		buf = append(buf, " ["...)
		buf = append(buf, scope...)
		buf = append(buf, ']')
	}
	buf = append(buf, ' ')
	buf = append(buf, message...)
	for _, attr := range attrs {
		text := attrText(attr.Value)
		buf = append(buf, ' ')
		buf = append(buf, attr.Key...)
		buf = append(buf, '=')
		if text == "" || strings.ContainsAny(text, " \t\n=\"") {
			buf = strconv.AppendQuote(buf, text)
		} else {
			buf = append(buf, text...)
		}
	}
	return append(buf, '\n')
}

func jsonLine(buf []byte, timestamp time.Time, level, scope string, message []byte, attrs []slog.Attr) []byte {
	buf = append(buf, `{"ts":"`...)
	buf = timestamp.UTC().AppendFormat(buf, timeLayout)
	buf = append(buf, `","level":"`...)
	buf = append(buf, level...)
	buf = append(buf, '"')
	if scope != "" {
		buf = append(buf, `,"scope":`...)
		buf = appendJSONString(buf, scope)
	}
	buf = append(buf, `,"msg":`...)
	buf = appendJSONString(buf, message)
	for _, attr := range attrs {
		switch attr.Key {
		case "ts", "level", "scope", "msg":
			continue
		}
		buf = append(buf, ',')
		buf = appendJSONString(buf, attr.Key)
		buf = append(buf, ':')
		value := attr.Value.Resolve()
		switch value.Kind() {
		case slog.KindInt64:
			buf = strconv.AppendInt(buf, value.Int64(), 10)
		case slog.KindUint64:
			buf = strconv.AppendUint(buf, value.Uint64(), 10)
		case slog.KindBool:
			buf = strconv.AppendBool(buf, value.Bool())
		case slog.KindFloat64:
			buf = strconv.AppendFloat(buf, value.Float64(), 'g', -1, 64)
		case slog.KindString:
			buf = appendJSONString(buf, value.String())
		default:
			buf = appendJSONString(buf, attrText(value))
		}
	}
	return append(buf, '}', '\n')
}

func appendJSONString[S []byte | string](buf []byte, s S) []byte {
	return jsonx.AppendString(buf, s, true)
}
