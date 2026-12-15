package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/clbi/tootithr/internal/apispec"
	"github.com/clbi/tootithr/internal/audit"
	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/backup"
	"github.com/clbi/tootithr/internal/config"
	"github.com/clbi/tootithr/internal/modules"
	"github.com/clbi/tootithr/internal/settings"
)

type operation struct {
	OperationID string `yaml:"operationId"`
	Ticket      string `yaml:"x-tootithr-ticket"`
	Planned     bool   `yaml:"x-tootithr-planned"`
}

// specOperations returns "METHOD /api/v1/path" for every operation.
func specOperations(t *testing.T) map[string]operation {
	t.Helper()
	var spec struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(apispec.OpenAPI, &spec); err != nil {
		t.Fatal(err)
	}
	ops := map[string]operation{}
	ids := map[string]bool{}
	for path, items := range spec.Paths {
		for method, node := range items {
			if method == "parameters" {
				continue
			}
			var op operation
			if err := node.Decode(&op); err != nil {
				t.Fatal(err)
			}
			if op.OperationID == "" || ids[op.OperationID] {
				t.Errorf("%s %s: missing or duplicate operationId %q", method, path, op.OperationID)
			}
			if !regexp.MustCompile(`^[A-Z]{1,3}-\d\d$`).MatchString(op.Ticket) {
				t.Errorf("%s %s: x-tootithr-ticket %q", method, path, op.Ticket)
			}
			ids[op.OperationID] = true
			ops[strings.ToUpper(method)+" /api/v1"+path] = op
		}
	}
	if len(ops) < 15 {
		t.Fatalf("only %d operations found; is the spec parsed?", len(ops))
	}
	return ops
}

// fullServer registers every package's routes, as cmd/tootithr does.
func fullServer() *Server {
	s := New(Deps{})
	log := slog.New(slog.DiscardHandler)
	auth.New(config.Config{LocalAccounts: true}, nil, log).Register(s)
	audit.Register(s, nil, log, auth.UserFrom)
	(&backup.Service{}).Register(s)
	settings.New(nil, func(string) string { return "" }, nil).Register(s)
	modules.Register(s, modules.Deps{Log: log})
	return s
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

func examplePath(p string) string {
	return pathParam.ReplaceAllStringFunc(p, func(m string) string {
		return "00000000-0000-0000-0000-000000000000"
	})
}

// TestOpenAPIMatchesRoutes keeps the spec and the server in step: every
// route the server registers is described, every operation that is not
// marked planned is served, and planned ones are not served yet (remove the
// marker when implementing one).
func TestOpenAPIMatchesRoutes(t *testing.T) {
	ops := specOperations(t)
	s := fullServer()

	for _, route := range s.routes {
		route = pathParam.ReplaceAllString(route, "{}")
		found := false
		for key := range ops {
			if pathParam.ReplaceAllString(key, "{}") == route {
				found = true
			}
		}
		if !found {
			t.Errorf("route %q is not in openapi.yaml", route)
		}
	}

	for key, op := range ops {
		method, path, _ := strings.Cut(key, " ")
		req, _ := http.NewRequest(method, examplePath(path), nil)
		_, pattern := s.api.Handler(req)
		if served := pattern != ""; served == op.Planned {
			if op.Planned {
				t.Errorf("%s (%s) is served; remove x-tootithr-planned", key, op.OperationID)
			} else {
				t.Errorf("%s (%s) is not served; implement it or mark it x-tootithr-planned", key, op.OperationID)
			}
		}
	}
}

func TestAPIErrorsAreJSON(t *testing.T) {
	s := New(Deps{})
	for _, c := range []struct {
		method, path string
		status       int
		code         string
	}{
		{http.MethodGet, "/api/v1/nothing", http.StatusNotFound, "not_found"},
		{http.MethodPost, "/api/v1/meta", http.StatusMethodNotAllowed, "method_not_allowed"},
	} {
		req, _ := http.NewRequest(c.method, c.path, nil)
		req.Header.Set("X-Request-ID", "test-1")
		rec := serve(s, req)
		var body struct {
			Error struct{ Code, RequestID string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s: %v: %s", c.method, c.path, err, rec.Body)
		}
		if rec.Code != c.status || body.Error.Code != c.code || body.Error.RequestID != "test-1" {
			t.Errorf("%s %s: %d %+v", c.method, c.path, rec.Code, body.Error)
		}
		if rec.Header().Get("X-Request-ID") != "test-1" {
			t.Errorf("%s %s: request id header %q", c.method, c.path, rec.Header().Get("X-Request-ID"))
		}
	}
	if rec := serve(s, mustReq(http.MethodPost, "/api/v1/meta")); !slices.Contains(strings.Split(rec.Header().Get("Allow"), ", "), "GET") {
		t.Errorf("Allow = %q", rec.Header().Get("Allow"))
	}
}

func TestMetaAndSpec(t *testing.T) {
	s := New(Deps{})
	rec := get(t, s, "/api/v1/meta")
	var meta map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil || meta["name"] != "TootitHR" || meta["version"] == "" {
		t.Errorf("meta = %s", rec.Body)
	}
	if _, err := time.Parse(time.RFC3339, meta["startedAt"]); err != nil {
		t.Errorf("startedAt = %q: %v", meta["startedAt"], err)
	}
	rec = get(t, s, "/api/v1/openapi.yaml")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "openapi: 3.1") {
		t.Errorf("spec: %d %.40s", rec.Code, rec.Body)
	}
}
