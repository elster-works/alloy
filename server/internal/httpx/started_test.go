package httpx

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/logx"
)

// A handler that fails after writing its response must not get a second,
// error response appended to it.
func TestErrorAfterResponseStarted(t *testing.T) {
	var logs bytes.Buffer
	r := NewRouter("/api/v1")
	r.Handle("partial", "GET", "/partial", func(w http.ResponseWriter, req *http.Request) error {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("partial")) //nolint:errcheck
		return errors.New("failed halfway")
	})
	h := ObserveWithTimeouts(logx.NewWriter(&logs, true), DefaultTimeouts, PrivateByDefault(r))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/partial", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "partial" {
		t.Errorf("got %d %q, want the handler's own 200 \"partial\"", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "request error after the response started") {
		t.Errorf("error not logged: %s", logs.String())
	}
}
