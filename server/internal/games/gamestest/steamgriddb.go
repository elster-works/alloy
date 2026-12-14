// Package gamestest provides the SteamGridDB server used by game and API tests.
package gamestest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// SteamGridDB serves scripts keyed by escaped paths relative to /api/v2.
type SteamGridDB struct {
	*httptest.Server
	mu       sync.Mutex
	routes   map[string]http.HandlerFunc
	requests map[string]int
}

func NewSteamGridDB(t testing.TB) *SteamGridDB {
	t.Helper()
	f := &SteamGridDB{routes: map[string]http.HandlerFunc{}, requests: map[string]int{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		path := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v2")
		f.mu.Lock()
		f.requests[path]++
		handler := f.routes[path]
		f.mu.Unlock()
		if handler == nil {
			http.NotFound(w, r)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *SteamGridDB) Handle(path string, handler http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = handler
}

func (f *SteamGridDB) Data(path, data string) {
	f.Handle(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"success":true,"data":%s}`, data)
	})
}

func (f *SteamGridDB) Status(path string, status int) {
	f.Handle(path, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
}

func (f *SteamGridDB) Count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[path]
}
