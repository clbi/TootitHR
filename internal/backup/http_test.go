package backup

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/clbi/tootithr/internal/auth"
	"github.com/clbi/tootithr/internal/db/dbq"
	"github.com/clbi/tootithr/internal/testdb"
)

func TestHTTP(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	seed(t, pool)
	svc := &Service{Pool: pool, TargetName: "folder", Passphrase: pass, Keep: 7, Hour: 2, Background: ctx}
	admin := dbq.User{ID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), Name: "Ada", IsAdmin: true}
	do := func(method string, u *dbq.User) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1/admin/backups", nil)
		if u != nil {
			r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{User: *u}))
		}
		w := httptest.NewRecorder()
		if method == http.MethodGet {
			svc.handleList(w, r)
		} else {
			svc.handleStart(w, r)
		}
		return w
	}
	if w := do(http.MethodGet, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := do(http.MethodGet, &dbq.User{ID: uuid.New()}); w.Code != http.StatusForbidden {
		t.Fatalf("not an admin: %d", w.Code)
	}
	// Off until a target is set.
	if w := do(http.MethodPost, &admin); w.Code != http.StatusConflict {
		t.Fatalf("start while off: %d %s", w.Code, w.Body)
	}
	svc.Target = Folder(t.TempDir())
	w := do(http.MethodPost, &admin)
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	var run Run
	json.NewDecoder(w.Body).Decode(&run)
	if run.StartedBy == nil || run.StartedBy.Name != "Ada" || run.State != StateRunning {
		t.Fatalf("started: %+v", run)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		w := do(http.MethodGet, &admin)
		var st statusJSON
		json.NewDecoder(w.Body).Decode(&st)
		if !st.Enabled || st.Next == nil || len(st.Backups) != 1 {
			t.Fatalf("status: %+v", st)
		}
		if st.Backups[0].State == StateSucceeded {
			if st.Backups[0].StartedBy == nil || st.Backups[0].StartedBy.Name != "Ada" {
				t.Fatalf("listed: %+v", st.Backups[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("backup did not finish: %+v", st.Backups[0])
		}
		time.Sleep(50 * time.Millisecond)
	}
}
