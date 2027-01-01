package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/testutil"
	"blood-mqtt/control/internal/types"
)

type fakeCore struct{}

func (fakeCore) Up() bool { return true }

func (fakeCore) Get(_ context.Context, path, _ string) (int, []byte, error) {
	return 200, []byte(`{"connections":2,"matched":0,"path":"` + path + `"}`), nil
}

func TestAPIAndWebhookDelivery(t *testing.T) {
	var got, tests atomic.Int32
	var fail atomic.Bool
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(400)
			return
		}
		if r.Header.Get("X-Key") != "k1" {
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("X-Blood-MQTT-Test") != "" {
			tests.Add(1)
			return
		}
		// The first attempt fails so that the retry is exercised.
		if got.Add(1) == 1 {
			w.WriteHeader(503)
		}
	}))
	defer hook.Close()

	var saved []config.Bridge
	m, _ := connectors.NewManager(nil, func(b []config.Bridge) error { saved = b; return nil })
	defer m.Close()
	a := &Server{Config: testutil.Config(), Manager: m, Core: fakeCore{}, Started: time.Now()}
	srv := httptest.NewServer(a.Handler(fstest.MapFS{"index.html": {Data: []byte("<html>dash</html>")}}))
	defer srv.Close()

	token := testutil.HS256(map[string]any{"sub": "x", "role": "admin", "exp": time.Now().Unix() + 60})
	call := func(method, path, body, tok string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	expect := func(status int, contains, method, path, body, tok string) {
		t.Helper()
		s, b := call(method, path, body, tok)
		if s != status || !strings.Contains(b, contains) {
			t.Fatalf("%s %s: %d %s", method, path, s, b)
		}
	}
	bridge := `{"name":"test","kind":"webhook","topic":"a/#","url":"` + hook.URL + `/in","headers":{"X-Key":"k1"}}`
	expect(200, "dash", "GET", "/", "", "")
	expect(200, `"status":"ok"`, "GET", "/api/health", "", "")
	expect(401, "unauthorized", "GET", "/api/stats", "", "")
	expect(204, "", "OPTIONS", "/api/bridges", "", "")
	expect(404, "not_found", "GET", "/api/nope", "", token)
	expect(200, "/api/clients/a%2Fb", "GET", "/api/clients/a%2Fb", "", token)
	expect(200, `"valid":true`, "POST", "/api/bridges/test", bridge, token)
	expect(502, "connection_failed", "POST", "/api/bridges/test", strings.Replace(bridge, "k1", "no", 1), token)
	expect(201, `"name":"test"`, "POST", "/api/bridges", bridge, token)
	expect(409, "name_taken", "POST", "/api/bridges", bridge, token)
	if len(saved) != 1 || tests.Load() != 1 {
		t.Fatal("saved", saved, tests.Load())
	}
	m.Publish(types.Message{Topic: "a/1", Payload: []byte("hi")})
	m.Publish(types.Message{Topic: "b", Payload: []byte("no")})
	testutil.Eventually(t, "delivery", func() bool { return m.Views()[0].Forwarded == 1 })
	fail.Store(true)
	m.Publish(types.Message{Topic: "a/1", Payload: []byte("hi")})
	testutil.Eventually(t, "failure", func() bool { return m.Views()[0].Failed == 1 })
	expect(200, `"last_error":"the endpoint answered 400"`, "GET", "/api/bridges", "", token)
	expect(200, `"forwarded":1`, "GET", "/api/stats", "", token)
	expect(204, "", "DELETE", "/api/bridges/test", "", token)
	expect(404, "not_found", "DELETE", "/api/bridges/test", "", token)
	// A deleted bridge stays in the totals.
	expect(200, `"matched":2`, "GET", "/api/stats", "", token)
	if len(saved) != 0 {
		t.Fatal("not saved")
	}
}
