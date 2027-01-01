package rules

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/testutil"
	"blood-mqtt/control/internal/types"
)

func query(t *testing.T, sql, topic, payload string) (map[string]any, bool) {
	t.Helper()
	q, err := ParseSQL(sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	s, _ := NewSchemas(nil)
	results, err := q.Run(&env{msg: types.Message{Topic: topic, Payload: []byte(payload), QoS: 1, ClientID: "dev-1"}, username: "alice", now: time.Unix(100, 0), schemas: s})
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
	s, err := NewSchemas([]Schema{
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
	got  []types.Message
	fail map[string]bool
}

func (f *fakeBridges) Publish(types.Message) {}

func (f *fakeBridges) Deliver(name string, m types.Message) error {
	f.mu.Lock()
	f.got = append(f.got, types.Message{Topic: name, Payload: m.Payload})
	f.mu.Unlock()
	if f.fail[name] {
		m.Report("boom")
	} else {
		m.Report("")
	}
	return nil
}

func TestEngine(t *testing.T) {
	bridges := &fakeBridges{fail: map[string]bool{"down": true}}
	schemas, _ := NewSchemas(nil)
	published := make(chan types.Outgoing, 16)
	e := NewEngine(bridges, schemas, func(m types.Outgoing) error { published <- m; return nil })
	e.Username = func(string) string { return "alice" }
	e.Permitted = auth.ACL{Fallback: "allow", Rules: []auth.ACLRule{{Who: "user", Name: "alice", Access: "publish", Effect: "deny", Topic: "secret/#"}}}.Publishes
	e.Banned = func(id string) bool { return id == "bad" }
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
	e.Handle(types.Message{Topic: "old/a", Payload: []byte(`{"temp":40}`), ClientID: "c"})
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
	e.Handle(types.Message{Topic: "sensors/a", Payload: []byte(`{"temp":40}`)})
	e.Handle(types.Message{Topic: "sensors/a", Payload: []byte(`{"temp":40}`), ClientID: "bad"})
	e.Handle(types.Message{Topic: "sensors/a", Payload: []byte(`{"temp":1}`), ClientID: "c"})
	// A delayed publish may not reach around the access rules.
	e.Handle(types.Message{Topic: "$delayed/0/secret/x", ClientID: "c"})
	e.Handle(types.Message{Topic: "$delayed/x/a", ClientID: "c"})
	if len(published) != 0 || e.Delayed.refused.Load() != 2 {
		t.Fatal(len(published), e.Delayed.refused.Load())
	}
	began := time.Now()
	e.Handle(types.Message{Topic: "$delayed/1/later/x", Payload: []byte("hi"), ClientID: "c"})
	if l := e.Delayed.List(); len(l) != 1 || l[0].Topic != "later/x" {
		t.Fatal(l)
	}
	if got := next(); got != "later/x hi" || time.Since(began) < time.Second {
		t.Fatal(got, time.Since(began))
	}
}

// A fallback that runs because a queue is full delivers again from inside the
// first delivery, which must not deadlock.
func TestFullQueueFallback(t *testing.T) {
	block := make(chan struct{})
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer hook.Close()
	m, err := connectors.NewManager([]config.Bridge{{Name: "slow", Kind: "webhook", URL: hook.URL}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	defer close(block)
	schemas, _ := NewSchemas(nil)
	published := make(chan types.Outgoing, connectors.QueueDepth*2)
	e := NewEngine(m, schemas, func(o types.Outgoing) error { published <- o; return nil })
	err = e.SetRules([]Rule{{ID: "r", Enabled: true, SQL: `SELECT * FROM "a"`, Actions: []Action{{Type: "bridge", Bridge: "slow"}},
		Fallback: []Action{{Type: "republish", Topic: "dlq"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for range connectors.QueueDepth + 10 {
		e.Handle(types.Message{Topic: "a", Payload: []byte("x"), ClientID: "c"})
	}
	testutil.Eventually(t, "fallback", func() bool { return len(published) > 0 })
}
