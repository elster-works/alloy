package logx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAppendJSONStringMatchesEncodingJSON(t *testing.T) {
	inputs := []string{
		"", "plain", `quote " and \ backslash`, "<script>&amp;</script>",
		"\x00\x01\b\f\n\r\t\x1f\x7f", "café     \U0001F600",
		"bad \xff utf8 \xc3", "\xe2\x80", "/clips/\xed\xa0\x80",
	}
	for b := 0; b < 256; b++ {
		inputs = append(inputs, string([]byte{byte(b)}), "a"+string([]byte{byte(b)})+"z")
	}
	for _, in := range inputs {
		want, _ := json.Marshal(in)
		if got := appendJSONString(nil, []byte(in)); !bytes.Equal(got, want) {
			t.Errorf("appendJSONString([]byte(%q)) = %s, json.Marshal gives %s", in, got, want)
		}
		if got := appendJSONString(nil, in); !bytes.Equal(got, want) {
			t.Errorf("appendJSONString(%q) = %s, json.Marshal gives %s", in, got, want)
		}
	}
}

func fixedRecord(level slog.Level, msg string, attrs ...slog.Attr) slog.Record {
	r := slog.NewRecord(time.Date(2026, 1, 31, 12, 0, 0, 123e6, time.UTC), level, msg, 0)
	r.AddAttrs(attrs...)
	return r
}

func accessRecord() slog.Record {
	return fixedRecord(slog.LevelInfo, "",
		slog.String("method", "GET"), slog.String("path", "/api/v1/clips/<x>"),
		slog.Int("status", 200), slog.Int64("ms", 12), slog.String("req", "ab12cd34"))
}

func TestLines(t *testing.T) {
	cases := []struct {
		name   string
		json   bool
		scope  string
		record slog.Record
		want   string
	}{
		{
			name: "json access", json: true, scope: "http", record: accessRecord(),
			want: `{"ts":"2026-01-31T12:00:00.123Z","level":"INFO","scope":"http","msg":"GET /api/v1/clips/\u003cx\u003e 200 12ms","req":"ab12cd34"}` + "\n",
		},
		{
			name: "text access", scope: "http", record: accessRecord(),
			want: "2026-01-31T12:00:00.123Z INFO  [http] GET /api/v1/clips/<x> 200 12ms req=ab12cd34\n",
		},
		{
			name: "json attrs", json: true, scope: "queue",
			record: fixedRecord(slog.LevelError, "failed", slog.Any("err", errors.New("boom \"x\"")),
				slog.Bool("ok", false), slog.Float64("f", 1.5), slog.Uint64("u", 7), slog.String("scope", "media")),
			want: `{"ts":"2026-01-31T12:00:00.123Z","level":"ERROR","scope":"media","msg":"failed","err":"boom \"x\"","ok":false,"f":1.5,"u":7}` + "\n",
		},
		{
			name: "text attrs", scope: "queue",
			record: fixedRecord(slog.LevelWarn, "slow", slog.String("key", "a b"), slog.String("empty", ""), slog.Int("n", 3)),
			want:   "2026-01-31T12:00:00.123Z WARN  [queue] slow key=\"a b\" empty=\"\" n=3\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			log := NewWriter(&buf, tc.json).With("scope", tc.scope)
			if err := log.Handler().Handle(t.Context(), tc.record); err != nil {
				t.Fatal(err)
			}
			if buf.String() != tc.want {
				t.Errorf("got  %s\nwant %s", buf.String(), tc.want)
			}
		})
	}
}

func TestManyAttrsSpill(t *testing.T) {
	var buf bytes.Buffer
	log := NewWriter(&buf, true)
	args := make([]any, 0, 40)
	for i := range 20 {
		args = append(args, strings.Repeat("k", i+1), i)
	}
	log.Info("many", args...)
	if !json.Valid(buf.Bytes()) || !strings.Contains(buf.String(), `"kkkkkkkkkkkkkkkkkkkk":19`) {
		t.Errorf("bad line %s", buf.String())
	}
}

func BenchmarkAccessLine(b *testing.B) {
	h := NewWriter(io.Discard, true).With("scope", "http").Handler()
	record := accessRecord()
	b.ReportAllocs()
	for b.Loop() {
		h.Handle(b.Context(), record) //nolint:errcheck
	}
}

func TestBufferedOutput(t *testing.T) {
	var out, errOut bytes.Buffer
	o := &output{out: &out, errOut: &errOut, buffered: true}
	log := slog.New(&handler{json: false, out: o})
	log.Info("one")
	log.Info("two")
	if out.Len() != 0 {
		t.Fatalf("INFO written before a flush: %q", out.String())
	}
	log.Warn("three")
	if !strings.Contains(out.String(), "one") || !strings.Contains(out.String(), "two") {
		t.Errorf("WARN did not flush the INFO lines before it: %q", out.String())
	}
	if !strings.Contains(errOut.String(), "three") {
		t.Errorf("WARN not on stderr: %q", errOut.String())
	}
	log.Info("four")
	Flush(log)
	if !strings.HasSuffix(out.String(), "four\n") {
		t.Errorf("Flush did not write the pending line: %q", out.String())
	}
	o.mu.Lock()
	armed := o.armed
	o.mu.Unlock()
	if armed {
		t.Error("timer still armed after Flush")
	}

	// Lines also go out by themselves after flushDelay.
	log.Info("five")
	deadline := time.Now().Add(5 * time.Second)
	for {
		o.mu.Lock()
		done := strings.Contains(out.String(), "five")
		o.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pending line never flushed")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A full buffer is written at once.
	big := strings.Repeat("x", flushSize)
	log.Info(big)
	o.mu.Lock()
	pending := len(o.pending)
	o.mu.Unlock()
	if pending != 0 {
		t.Errorf("%d bytes still pending after a full buffer", pending)
	}
}

// BenchmarkAccessLog writes access lines to a real file from every core, as
// the server does under load, buffered (as New does) and unbuffered.
func BenchmarkAccessLog(b *testing.B) {
	for _, buffered := range []bool{false, true} {
		name := "unbuffered"
		if buffered {
			name = "buffered"
		}
		b.Run(name, func(b *testing.B) {
			f, err := os.Create(b.TempDir() + "/log")
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			log := slog.New(&handler{json: true, out: &output{out: f, errOut: f, buffered: buffered}})
			h := log.With("scope", "http").Handler()
			record := accessRecord()
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					h.Handle(b.Context(), record) //nolint:errcheck
				}
			})
			Flush(log)
		})
	}
}
