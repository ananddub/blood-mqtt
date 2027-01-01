package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/core"
	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/testutil"
	"blood-mqtt/control/internal/types"
)

type fakeBroker struct {
	mu       sync.Mutex
	policy   core.Policy
	restarts int
}

func (f *fakeBroker) Publish(types.Outgoing) error { return nil }

func (f *fakeBroker) Kick(id string) (bool, error) { return id == "here/now", nil }

func (f *fakeBroker) SetPolicy(p core.Policy) error {
	f.mu.Lock()
	f.policy = p
	f.mu.Unlock()
	return nil
}

func (f *fakeBroker) Username(string) string { return "" }

func (f *fakeBroker) Restart() { f.restarts++ }

func TestControlAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.state.json")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := connectors.NewManager(nil, func([]config.Bridge) error { return nil })
	defer m.Close()
	broker := &fakeBroker{}
	ctl, err := control.New(testutil.Config(), st, m, broker)
	if err != nil {
		t.Fatal(err)
	}
	a := &Server{Config: testutil.Config(), Manager: m, Core: fakeCore{}, Started: time.Now(), Control: ctl}
	srv := httptest.NewServer(a.Handler(fstest.MapFS{}))
	defer srv.Close()
	admin := testutil.HS256(map[string]any{"sub": "x", "role": "admin", "exp": time.Now().Unix() + 60})
	expect := func(status int, contains, method, path, body string) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+admin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != status || !strings.Contains(string(b), contains) {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
	}
	for _, p := range []string{"rules", "schemas", "delayed", "rewrites", "auto-subscribe", "banned", "auth/users"} {
		expect(200, "[]", "GET", "/api/"+p, "")
	}
	expect(201, `"sink"`, "POST", "/api/bridges", `{"name":"sink","kind":"webhook","topic":"","url":"http://127.0.0.1:1"}`)
	expect(201, `"s1"`, "POST", "/api/schemas", `{"name":"s1","type":"json","definition":"{\"type\":\"object\"}"}`)
	rule := `{"id":"r1","sql":"SELECT * FROM \"a/#\"","enabled":true,"schema":"s1","actions":[{"type":"bridge","bridge":"sink"}]}`
	expect(422, "no bridge", "POST", "/api/rules", strings.Replace(rule, `"bridge":"sink"`, `"bridge":"nope"`, 1))
	expect(201, `"r1"`, "POST", "/api/rules", rule)
	expect(409, "name_taken", "POST", "/api/rules", rule)
	expect(200, `"enabled":false`, "PUT", "/api/rules/r1", strings.Replace(rule, "true", "false", 1))
	expect(404, "not_found", "PUT", "/api/rules/r2", rule)
	expect(409, "in_use", "DELETE", "/api/bridges/sink", "")
	expect(409, "in_use", "DELETE", "/api/schemas/s1", "")
	expect(200, `"matched":true,"output":{"t":5}`, "POST", "/api/rules/test", `{"sql":"SELECT payload.t AS t FROM \"a\"","topic":"a","payload":"{\"t\":5}"}`)
	expect(200, "does not match FROM", "POST", "/api/rules/test", `{"sql":"SELECT * FROM \"a\"","topic":"b"}`)
	expect(422, "invalid_sql", "POST", "/api/rules/test", `{"sql":"SELEC","topic":"b"}`)
	expect(204, "", "DELETE", "/api/rules/r1", "")
	expect(204, "", "DELETE", "/api/schemas/s1", "")
	expect(201, `"w1"`, "POST", "/api/rewrites", `{"id":"w1","filter":"a/#","pattern":"a","target":"b"}`)
	expect(204, "", "DELETE", "/api/rewrites/w1", "")
	expect(200, "${clientid}", "PUT", "/api/auto-subscribe", `[{"topic":"cmd/${clientid}","qos":1}]`)
	expect(201, `"value":"c9"`, "POST", "/api/banned", `{"by":"clientid","value":"c9","seconds":60}`)
	expect(201, `"value":"10.0.0.1"`, "POST", "/api/banned", `{"by":"ip","value":"::ffff:10.0.0.1"}`)
	broker.mu.Lock()
	if len(broker.policy.BannedClients) != 1 || len(broker.policy.BannedIPs) != 1 || len(broker.policy.Subscribe) != 1 {
		t.Fatal(broker.policy)
	}
	broker.mu.Unlock()
	expect(204, "", "DELETE", "/api/banned/clientid/c9", "")
	expect(404, "not_found", "DELETE", "/api/banned/clientid/c9", "")
	expect(204, "", "POST", "/api/clients/here%2Fnow/kick", "")
	expect(404, "not connected", "POST", "/api/clients/gone/kick", "")
	expect(201, `"bob"`, "POST", "/api/auth/users", `{"username":"bob","password":"longenough"}`)
	expect(422, "8 characters", "POST", "/api/auth/users", `{"username":"bob","password":"short"}`)
	backends := `[{"type":"builtin"},{"type":"http","url":"http://u:secretpw@h.example/auth","headers":{"X-K":"hidden-value"}}]`
	expect(200, `"X-K":"***"`, "PUT", "/api/auth", backends)
	// Sending the redacted form back keeps the secrets.
	expect(200, `"url":"http://h.example"`, "PUT", "/api/auth", `[{"type":"http","url":"http://h.example","headers":{"X-K":"***"}}]`)
	if b := st.Get().Auth[0]; !strings.Contains(b.URL, "secretpw") || b.Headers["X-K"] != "hidden-value" {
		t.Fatal(b)
	}
	expect(200, `"pending":true`, "PUT", "/api/acl", `{"fallback":"allow","rules":[{"who":"anyone","access":"publish","effect":"deny","topic":"x"}]}`)
	expect(200, `"pending":false`, "POST", "/api/acl/apply", "")
	expect(200, `"pending":true`, "PUT", "/api/acl", `{"fallback":"allow","rules":[]}`)
	expect(200, `"pending":false`, "POST", "/api/acl/apply", "")
	if broker.restarts != 2 {
		t.Fatal(broker.restarts)
	}
	again, err := store.Open(path)
	if err != nil || len(again.Get().Users) != 1 || len(again.Get().Auto) != 1 {
		t.Fatal("not persisted", err)
	}
}

func TestRuleTestEndpoint(t *testing.T) {
	dir := t.TempDir()
	cfg := testutil.Config()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	manager, _ := connectors.NewManager(nil, nil)
	ctl, err := control.New(cfg, st, manager, &fakeBroker{})
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Auth.Close()
	audit, err := observability.OpenAudit(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	h := (&Server{Config: cfg, Manager: manager, Core: nil, Control: ctl, Audit: audit, Started: time.Now()}).Handler(fstest.MapFS{})
	token := testutil.HS256(map[string]any{"sub": "x", "role": "admin", "exp": time.Now().Unix() + 60})
	test := func(sql, payload string) string {
		body, _ := json.Marshal(map[string]any{"sql": sql, "topic": "t", "payload": payload, "clientid": "c"})
		r := httptest.NewRequest("POST", "/api/rules/test", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return fmt.Sprint(w.Code, " ", strings.TrimSpace(w.Body.String()))
	}
	for _, c := range []struct{ sql, payload, want string }{
		{`SELECT CASE WHEN payload.v IN (1,2) AND clientid =~ '^c' THEN 'y' END AS r FROM "t"`, `{"v":2}`,
			`200 {"matched":true,"output":{"r":"y"}}`},
		{`FOREACH payload.a AS x DO x INCASE x > 1 FROM "t"`, `{"a":[1,2,3]}`,
			`200 {"matched":true,"output":{"x":2},"outputs":[{"x":2},{"x":3}]}`},
		{`FOREACH payload.a FROM "t"`, `{"a":[]}`, `200 {"matched":false,"reason":"FOREACH gave no items: it needs an array with an item INCASE keeps"}`},
		{`SELECT count(*) AS n FROM "t" CountWindow(5)`, `1`,
			`200 {"matched":true,"output":{"n":1},"outputs":[{"n":1}],"note":"window preview: the aggregates cover this one sample"}`},
		{`SELECT count(*) AS n FROM "t" WHERE false CountWindow(5)`, `1`, `200 {"matched":false,"reason":"WHERE is not true for this message"}`},
	} {
		if got := test(c.sql, c.payload); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.sql, got, c.want)
		}
	}
	if got := test(`SELECT * FROM "t" WHERE`, ""); !strings.HasPrefix(got, fmt.Sprint(http.StatusUnprocessableEntity)) {
		t.Error(got)
	}
}
