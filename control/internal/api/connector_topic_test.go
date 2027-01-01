package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/testutil"
	"blood-mqtt/control/internal/types"
)

// A connector needs no topic: rules route to it. A topic still routes directly.
func TestConnectorWithoutTopic(t *testing.T) {
	cfg := testutil.Config()
	path := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(path, []byte("[jwt]\nsecret = \""+cfg.JWT.Secret+"\"\n"), 0o600)
	m, _ := connectors.NewManager(nil, func(b []config.Bridge) error { return config.SaveBridges(path, b) })
	defer m.Close()
	st, _ := store.Open(filepath.Join(t.TempDir(), "state.json"))
	ctl, err := control.New(cfg, st, m, &fakeBroker{})
	if err != nil {
		t.Fatal(err)
	}
	a := &Server{Config: cfg, Manager: m, Core: fakeCore{}, Started: time.Now(), Control: ctl}
	srv := httptest.NewServer(a.Handler(fstest.MapFS{}))
	defer srv.Close()
	call := func(method, p, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+p, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+auth.SignToken(cfg, "a", "admin", time.Hour, time.Now()))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	for _, body := range []string{
		`{"name":"plain","kind":"webhook","url":"http://127.0.0.1:1/x"}`,
		`{"name":"direct","kind":"webhook","url":"http://127.0.0.1:1/x","topic":"old/#"}`,
	} {
		if code, out := call("POST", "/api/bridges", body); code != 201 {
			t.Fatal(code, out)
		}
	}
	if code, out := call("POST", "/api/rules", `{"id":"r1","enabled":true,"sql":"SELECT * FROM \"a/#\", \"b\"","actions":[{"type":"bridge","bridge":"plain"}]}`); code != 201 {
		t.Fatal(code, out)
	}
	var views []connectors.BridgeView
	_, out := call("GET", "/api/bridges", "")
	if err := json.Unmarshal([]byte(out), &views); err != nil || len(views) != 2 {
		t.Fatal(out)
	}
	if r := views[0].Routes; views[0].Topic != "" || len(r) != 1 || r[0].Rule != "r1" || strings.Join(r[0].Topics, " ") != "a/# b" {
		t.Fatalf("%+v", views[0])
	}
	if views[1].Topic != "old/#" || views[1].Routes != nil {
		t.Fatalf("%+v", views[1])
	}
	// The connector without a topic gets nothing directly.
	m.Publish(types.Message{Topic: "old/x"})
	if p, _ := m.View("plain"); p.Matched != 0 {
		t.Fatal("matched without a topic")
	}
	if d, _ := m.View("direct"); d.Matched != 1 {
		t.Fatal("the topic no longer routes")
	}
	// Both survive a reload of the configuration file.
	again, err := config.Load(path)
	if err != nil || len(again.Bridges) != 2 || again.Bridges[0].Topic != "" || again.Bridges[1].Topic != "old/#" {
		t.Fatal(err)
	}
}
