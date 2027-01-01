package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func query(t *testing.T, sql, topic, payload string) (map[string]any, bool) {
	t.Helper()
	q, err := ParseSQL(sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	s, _ := newSchemas(nil)
	results, err := q.Run(&env{msg: Message{Topic: topic, Payload: []byte(payload), QoS: 1, ClientID: "dev-1"}, username: "alice", now: time.Unix(100, 0), schemas: s})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	if len(results) == 0 {
		return nil, false
	}
	return results[0].out, true
}

func TestSQL(t *testing.T) {
	const payload = `{"temp":31.5,"unit":"C","d":{"id":"a7","tags":["x","y"]},"on":true}`
	for _, where := range []string{
		`payload.temp > 30 and payload.unit = 'C'`,
		`payload.temp * 2 = 63 and not payload.temp < 0`,
		`payload.d.id like 'a%' and payload.d.tags[1] = 'y'`,
		`qos in (1, 2) and clientid = 'dev-1' and username != 'bob'`,
		`payload.missing is null and payload.on = true and payload.d is not null`,
		`topic_level(2) = 'kitchen' and upper(payload.unit) = 'C' and len(payload.d.tags) = 2`,
		`startswith(topic, 'sensors/') or 1 / 0 > 1`,
		`timestamp = 100000 and concat('a', 1, true) = 'a1true'`,
		`payload.d.id not in ('zz') and payload.unit not like 'F%'`,
		`-payload.temp < -31 and substr('héllo', 1, 2) = 'él'`,
	} {
		if _, ok := query(t, `SELECT * FROM "sensors/#" WHERE `+where, "sensors/kitchen", payload); !ok {
			t.Error("false:", where)
		}
	}
	for _, where := range []string{
		`payload.temp > '30'`, `payload.missing > 0`, `payload.missing != 1`, `1 / 0 = 1 / 0`, `payload.d.tags[9] = 'x'`,
	} {
		if _, ok := query(t, `SELECT * FROM "#" WHERE `+where, "a", payload); ok {
			t.Error("true:", where)
		}
	}
	out, _ := query(t, `SELECT payload.d.id, payload.temp * 2 AS double, clientid, upper(username) AS who FROM "#"`, "a", payload)
	if got, _ := json.Marshal(out); string(got) != `{"clientid":"dev-1","double":63,"id":"a7","who":"ALICE"}` {
		t.Fatal(string(got))
	}
	if _, ok := query(t, `select * from "#" where payload = 'plain text'`, "a", "plain text"); !ok {
		t.Error("a text payload compares as a string")
	}
	for _, bad := range []string{
		``, `SELECT FROM "a"`, `SELECT * FROM a`, `SELECT * FROM "a/#/b"`, `SELECT * FROM "a" WHERE`,
		`SELECT * FROM "a" WHERE nope(1)`, `SELECT * FROM "a" WHERE 'x`, `SELECT * FROM "a" x`,
		`SELECT * FROM "a" WHERE ` + strings.Repeat("(", 500) + "1" + strings.Repeat(")", 500),
	} {
		if _, err := ParseSQL(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}

// descriptors is a FileDescriptorSet for: message Reading { string id = 1; int32 temp = 2; }
func descriptors(t *testing.T) string {
	field := func(name string, n int32, kind descriptorpb.FieldDescriptorProto_Type) *descriptorpb.FieldDescriptorProto {
		return &descriptorpb.FieldDescriptorProto{Name: &name, Number: &n, Type: &kind,
			Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()}
	}
	raw, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{{
		Name: proto.String("r.proto"), Syntax: proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("Reading"), Field: []*descriptorpb.FieldDescriptorProto{
			field("id", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING),
			field("temp", 2, descriptorpb.FieldDescriptorProto_TYPE_INT32),
		}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func TestSchemas(t *testing.T) {
	s, err := newSchemas([]Schema{
		{Name: "j", Type: "json", Definition: `{"type":"object","required":["temp"],"properties":{"temp":{"type":"number"}}}`},
		{Name: "a", Type: "avro", Definition: `{"type":"record","name":"R","fields":[{"name":"temp","type":"int"}]}`},
		{Name: "p", Type: "protobuf", Message: "Reading", Definition: descriptors(t)},
	})
	if err != nil {
		t.Fatal(err)
	}
	check := func(name string, payload []byte, want string) {
		t.Helper()
		v, err := s.Decode(name, payload)
		got, _ := json.Marshal(v)
		if want == "" {
			if err == nil {
				t.Errorf("%s accepted %q as %s", name, payload, got)
			}
		} else if err != nil || string(got) != want {
			t.Errorf("%s %q: %s %v", name, payload, got, err)
		}
	}
	check("j", []byte(`{"temp":1}`), `{"temp":1}`)
	check("j", []byte(`{"temp":"x"}`), "")
	check("j", []byte(`not json`), "")
	check("a", []byte{0x54}, `{"temp":42}`)
	check("a", []byte{}, "")
	check("p", []byte{0x0a, 0x01, 'k', 0x10, 0x07}, `{"id":"k","temp":7}`)
	check("p", []byte(`{"temp":1}`), "")
	for _, bad := range []Schema{
		{Name: "x", Type: "json", Definition: `{"$ref":"file:///etc/passwd"}`},
		{Name: "x", Type: "avro", Definition: `nope`},
		{Name: "x", Type: "protobuf", Message: "Nope", Definition: descriptors(t)},
		{Name: "x", Type: "xml"},
	} {
		if _, err := compileSchema(bad); err == nil {
			t.Error("accepted", bad.Type, bad.Definition)
		}
	}
}

type fakeBridges struct {
	mu   sync.Mutex
	got  []Message
	fail map[string]bool
}

func (f *fakeBridges) Publish(Message) {}
func (f *fakeBridges) Deliver(name string, m Message) error {
	f.mu.Lock()
	f.got = append(f.got, Message{Topic: name, Payload: m.Payload})
	f.mu.Unlock()
	if f.fail[name] {
		m.report("boom")
	} else {
		m.report("")
	}
	return nil
}

func TestEngine(t *testing.T) {
	bridges := &fakeBridges{fail: map[string]bool{"down": true}}
	schemas, _ := newSchemas(nil)
	published := make(chan outgoing, 16)
	e := newEngine(bridges, schemas, func(m outgoing) error { published <- m; return nil })
	e.username = func(string) string { return "alice" }
	e.permitted = ACL{"allow", []ACLRule{{"user", "alice", "publish", "deny", "secret/#"}}}.Publishes
	e.banned = func(id string) bool { return id == "bad" }
	if err := e.SetRewrites([]Rewrite{{ID: "w", Filter: "old/#", Pattern: "^old/(.+)$", Target: "sensors/$1"}}); err != nil {
		t.Fatal(err)
	}
	err := e.SetRules([]Rule{{ID: "r", Enabled: true, SQL: `SELECT payload.temp AS t, topic FROM "sensors/#" WHERE payload.temp > 30`,
		Actions: []Action{{Type: "bridge", Bridge: "up"}, {Type: "bridge", Bridge: "down"},
			{Type: "republish", Topic: "alerts/${topic}", Payload: "${username}:${t}"}},
		Fallback: []Action{{Type: "republish", Topic: "dlq/${bridge}", Payload: "${error} ${t}"}}}})
	if err != nil {
		t.Fatal(err)
	}
	next := func() string {
		t.Helper()
		select {
		case m := <-published:
			return m.Topic + " " + string(m.Payload)
		case <-time.After(3 * time.Second):
			t.Fatal("nothing published")
			return ""
		}
	}
	e.Handle(Message{Topic: "old/a", Payload: []byte(`{"temp":40}`), ClientID: "c"})
	for _, want := range []string{`sensors/a {"temp":40}`, "dlq/down boom 40", "alerts/sensors/a alice:40"} {
		if got := next(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	v := e.Views()[0]
	if v.Passed != 1 || v.Succeeded != 3 || v.Failed != 1 || v.Fallbacks != 1 {
		t.Fatalf("%+v", v)
	}
	// Our own republishes, banned clients and cold readings do nothing.
	e.Handle(Message{Topic: "sensors/a", Payload: []byte(`{"temp":40}`)})
	e.Handle(Message{Topic: "sensors/a", Payload: []byte(`{"temp":40}`), ClientID: "bad"})
	e.Handle(Message{Topic: "sensors/a", Payload: []byte(`{"temp":1}`), ClientID: "c"})
	// A delayed publish may not reach around the access rules.
	e.Handle(Message{Topic: "$delayed/0/secret/x", ClientID: "c"})
	e.Handle(Message{Topic: "$delayed/x/a", ClientID: "c"})
	if len(published) != 0 || e.delayed.refused.Load() != 2 {
		t.Fatal(len(published), e.delayed.refused.Load())
	}
	began := time.Now()
	e.Handle(Message{Topic: "$delayed/1/later/x", Payload: []byte("hi"), ClientID: "c"})
	if l := e.delayed.List(); len(l) != 1 || l[0].Topic != "later/x" {
		t.Fatal(l)
	}
	if got := next(); got != "later/x hi" || time.Since(began) < time.Second {
		t.Fatal(got, time.Since(began))
	}
}

func TestACL(t *testing.T) {
	a := ACL{"deny", []ACLRule{{"client", "c1", "publish", "deny", "a/private"}, {"anyone", "", "all", "allow", "a/#"}, {"anyone", "", "publish", "allow", "#"}}}
	for _, c := range []struct {
		id, topic string
		want      bool
	}{{"c1", "a/private", false}, {"c2", "a/private", true}, {"c1", "b", true}, {"c1", "$SYS/x", false}} {
		if a.Publishes("u", c.id, c.topic) != c.want {
			t.Error(c)
		}
	}
}

func TestAuthChain(t *testing.T) {
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		_ = json.NewDecoder(r.Body).Decode(&q)
		switch {
		case q["username"] == "web" && q["password"] == "pw":
			_, _ = io.WriteString(w, `{"result":"allow"}`)
		case q["username"] == "other":
			_, _ = io.WriteString(w, `{"result":"ignore"}`)
		default:
			w.WriteHeader(401)
		}
	}))
	defer hook.Close()
	hash, _ := hashPassword("correct horse")
	state := State{Auth: []Backend{{Type: "builtin"}, {Type: "jwt"}, {Type: "http", URL: hook.URL}},
		Users: []User{{"bob", hash}}}
	a := newAuth(testConfig(), func() State { return state })
	token := hs256(map[string]any{"sub": "dev", "role": "mqtt", "exp": time.Now().Unix() + 60})
	for _, c := range []struct {
		user, pass string
		want       bool
	}{
		{"bob", "correct horse", true}, {"bob", "correct horse", true}, {"bob", "wrong", false},
		{"dev", token, true}, {"mallory", token, false}, {"web", "pw", true}, {"web", "no", false}, {"other", "x", false},
	} {
		if ok, _ := a.Verify(context.Background(), c.user, c.pass); ok != c.want {
			t.Error(c.user, c.pass, ok)
		}
	}
	srv := httptest.NewServer(a.handler("tok"))
	defer srv.Close()
	ask := func(token, pass string) int {
		body, _ := json.Marshal(map[string]any{"username": "bob", "password": []byte(pass)})
		req, _ := http.NewRequest("POST", srv.URL, strings.NewReader(string(body)))
		req.Header.Set("X-Token", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if ask("tok", "correct horse") != 200 || ask("tok", "no") != 401 || ask("bad", "correct horse") != 403 {
		t.Fatal("handler")
	}
}

type fakeBroker struct {
	mu       sync.Mutex
	policy   policy
	restarts int
}

func (f *fakeBroker) Publish(outgoing) error       { return nil }
func (f *fakeBroker) Kick(id string) (bool, error) { return id == "here/now", nil }
func (f *fakeBroker) SetPolicy(p policy) error     { f.mu.Lock(); f.policy = p; f.mu.Unlock(); return nil }
func (f *fakeBroker) Username(string) string       { return "" }
func (f *fakeBroker) Restart()                     { f.restarts++ }

func TestControlAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.state.json")
	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := NewManager(nil, func([]BridgeConfig) error { return nil })
	defer m.Close()
	broker := &fakeBroker{}
	control, err := newControl(testConfig(), store, m, broker)
	if err != nil {
		t.Fatal(err)
	}
	a := &api{cfg: testConfig(), manager: m, core: fakeCore{}, started: time.Now(), control: control}
	srv := httptest.NewServer(a.handler(fstest.MapFS{}))
	defer srv.Close()
	admin := hs256(map[string]any{"sub": "x", "role": "admin", "exp": time.Now().Unix() + 60})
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
	if b := store.Get().Auth[0]; !strings.Contains(b.URL, "secretpw") || b.Headers["X-K"] != "hidden-value" {
		t.Fatal(b)
	}
	expect(200, `"pending":true`, "PUT", "/api/acl", `{"fallback":"allow","rules":[{"who":"anyone","access":"publish","effect":"deny","topic":"x"}]}`)
	expect(200, `"pending":false`, "POST", "/api/acl/apply", "")
	expect(200, `"pending":true`, "PUT", "/api/acl", `{"fallback":"allow","rules":[]}`)
	expect(200, `"pending":false`, "POST", "/api/acl/apply", "")
	if broker.restarts != 2 {
		t.Fatal(broker.restarts)
	}
	again, err := openStore(path)
	if err != nil || len(again.Get().Users) != 1 || len(again.Get().Auto) != 1 {
		t.Fatal("not persisted", err)
	}
}

// A fallback that runs because a queue is full delivers again from inside the
// first delivery, which must not deadlock.
func TestFullQueueFallback(t *testing.T) {
	block := make(chan struct{})
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer hook.Close()
	m, err := NewManager([]BridgeConfig{{Name: "slow", Kind: "webhook", URL: hook.URL}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	defer close(block)
	schemas, _ := newSchemas(nil)
	published := make(chan outgoing, queueDepth*2)
	e := newEngine(m, schemas, func(o outgoing) error { published <- o; return nil })
	err = e.SetRules([]Rule{{ID: "r", Enabled: true, SQL: `SELECT * FROM "a"`, Actions: []Action{{Type: "bridge", Bridge: "slow"}},
		Fallback: []Action{{Type: "republish", Topic: "dlq"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for range queueDepth + 10 {
		e.Handle(Message{Topic: "a", Payload: []byte("x"), ClientID: "c"})
	}
	eventually(t, "fallback", func() bool { return len(published) > 0 })
}

func TestRestoreSecretsSameHost(t *testing.T) {
	a := Backend{Type: "postgres", URL: "postgres://u:first@db/one"}
	b := Backend{Type: "postgres", URL: "postgres://u:second@db/two"}
	stored := []Backend{a, b}
	restoreSecrets(stored, nil)
	shown := publicBackends(stored)

	kept := []Backend{shown[1]} // the first one is removed
	restoreSecrets(kept, stored)
	if kept[0].URL != b.URL {
		t.Fatalf("kept backend got %q", kept[0].URL)
	}
}
