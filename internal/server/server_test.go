package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	return serve(h, mustReq(http.MethodGet, path))
}

func mustReq(method, path string) *http.Request { return httptest.NewRequest(method, path, nil) }

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestHealthz(t *testing.T) {
	s := New(Deps{Ready: func(context.Context) error { return errors.New("db down") }})
	rec := get(t, s, "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Status string `json:"status"`
		Build  struct {
			Version string `json:"version"`
		} `json:"build"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "ok" || body.Build.Version == "" {
		t.Errorf("body = %s", rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing security headers")
	}
}

func TestReadyz(t *testing.T) {
	var readyErr error
	s := New(Deps{Ready: func(context.Context) error { return readyErr }})
	if rec := get(t, s, "/readyz"); rec.Code != http.StatusOK {
		t.Errorf("ready: status %d", rec.Code)
	}
	readyErr = errors.New("db down")
	if rec := get(t, s, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("not ready: status %d", rec.Code)
	}
	readyErr = nil
	s.Drain()
	if rec := get(t, s, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("draining: status %d", rec.Code)
	}
}

func TestRoutes(t *testing.T) {
	front := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("app")) })
	s := New(Deps{Frontend: front})
	if rec := get(t, s, "/files/123"); rec.Body.String() != "app" {
		t.Errorf("frontend route: %q", rec.Body.String())
	}
	rec := get(t, s, "/api/v1/nothing")
	if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("api 404: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := get(t, s, "/api/v1/meta"); rec.Header().Get("X-Request-ID") == "" {
		t.Error("no request id")
	}
}

func TestRecoverer(t *testing.T) {
	boom := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })
	s := New(Deps{Frontend: boom})
	if rec := get(t, s, "/"); rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d", rec.Code)
	}
}
