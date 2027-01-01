package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/testutil"
)

func TestRBACAndAudit(t *testing.T) {
	cfg := testutil.Config()
	audit, err := observability.OpenAudit(filepath.Join(t.TempDir(), "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := connectors.NewManager(nil, func([]config.Bridge) error { return nil })
	st, _ := store.Open(filepath.Join(t.TempDir(), "state.json"))
	ctl, err := control.New(cfg, st, m, &fakeBroker{})
	if err != nil {
		t.Fatal(err)
	}
	a := &Server{Config: cfg, Manager: m, Core: fakeCore{}, Started: time.Now(), Control: ctl, Audit: audit}
	srv := httptest.NewServer(a.Handler(fstest.MapFS{}))
	defer srv.Close()
	call := func(role, method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+auth.SignToken(cfg, role+"-user", role, time.Hour, time.Now()))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	ban := `{"by":"clientid","value":"x"}`
	user := `{"username":"bob","password":"a-very-secret-password"}`
	for _, c := range []struct {
		role, method, path, body string
		want                     int
	}{
		{"viewer", "GET", "/api/rules", "", 200},
		{"viewer", "GET", "/api/gateways", "", 200},
		{"viewer", "GET", "/api/traces", "", 403},
		{"viewer", "GET", "/api/audit", "", 403},
		{"viewer", "POST", "/api/banned", ban, 403},
		{"operator", "POST", "/api/banned", ban, 201},
		{"operator", "POST", "/api/traces", `{"topic":"a/#"}`, 201},
		{"operator", "POST", "/api/auth/users", user, 403},
		{"operator", "PUT", "/api/gateways/stomp", `{"enabled":false,"listen":"127.0.0.1:1"}`, 403},
		{"operator", "POST", "/api/tokens", `{"sub":"x","role":"admin"}`, 403},
		{"operator", "GET", "/api/audit", "", 403},
		{"admin", "POST", "/api/auth/users", user, 201},
		{"admin", "POST", "/api/tokens", `{"sub":"x","role":"viewer"}`, 201},
		{"admin", "POST", "/api/tokens", `{"sub":"x","role":"root"}`, 422},
		{"mqtt", "GET", "/api/rules", "", 403},
	} {
		if got, body := call(c.role, c.method, c.path, c.body); got != c.want {
			t.Errorf("%s %s %s = %d %s, want %d", c.role, c.method, c.path, got, body, c.want)
		}
	}
	code, body := call("admin", "GET", "/api/audit", "")
	if code != 200 || !strings.Contains(body, `"username":"bob"`) || !strings.Contains(body, `"status":403`) {
		t.Fatal(code, body)
	}
	if strings.Contains(body, "a-very-secret-password") {
		t.Fatal("the audit log holds a password")
	}
	again, _ := observability.OpenAudit(audit.Path)
	if len(again.List()) != len(audit.List()) {
		t.Fatal("the audit log was not reread")
	}
}
