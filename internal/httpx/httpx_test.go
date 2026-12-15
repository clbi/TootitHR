package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequestIDs(t *testing.T) {
	var seen string
	h := RequestIDs(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = RequestID(r.Context()) }))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if len(seen) != 20 || rec.Header().Get(RequestIDHeader) != seen {
		t.Errorf("generated id %q, header %q", seen, rec.Header().Get(RequestIDHeader))
	}

	for in, keep := range map[string]bool{"abc-123.X_y": true, "has space": false, strings.Repeat("a", 65): false, "<script>": false} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(RequestIDHeader, in)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if (seen == in) != keep {
			t.Errorf("client id %q: kept = %v", in, seen == in)
		}
	}
}

func TestWriteError(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(WithRequestID(req.Context(), "rid"))
	rec := httptest.NewRecorder()
	WriteInvalid(rec, req, "name", "name is required")
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	var body struct{ Error Error }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error != (Error{Code: CodeInvalid, Message: "name is required", RequestID: "rid", Field: "name"}) {
		t.Errorf("body = %+v", body.Error)
	}
}

func TestDecodeJSON(t *testing.T) {
	type in struct {
		Name string `json:"name"`
	}
	cases := []struct {
		body, ct string
		ok       bool
		status   int
	}{
		{`{"name":"a"}`, "application/json", true, 0},
		{`{"name":"a"}`, "", true, 0},
		{`{"name":"a"}`, "text/plain", false, http.StatusUnsupportedMediaType},
		{`{"nope":1}`, "application/json", false, http.StatusBadRequest},
		{`{"name":"a"} {}`, "application/json", false, http.StatusBadRequest},
		{``, "application/json", false, http.StatusBadRequest},
		{`{"name":"` + strings.Repeat("a", MaxJSONBody) + `"}`, "application/json", false, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(c.body))
		if c.ct != "" {
			req.Header.Set("Content-Type", c.ct)
		}
		rec := httptest.NewRecorder()
		var v in
		if got := DecodeJSON(rec, req, &v); got != c.ok {
			t.Errorf("%.30q: ok = %v", c.body, got)
		}
		if !c.ok && rec.Code != c.status {
			t.Errorf("%.30q: status %d, want %d", c.body, rec.Code, c.status)
		}
	}
}
