package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestRBACAndAudit(t *testing.T) {
	cfg := testConfig()
	audit, err := openAudit(filepath.Join(t.TempDir(), "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := NewManager(nil, func([]BridgeConfig) error { return nil })
	store, _ := openStore(filepath.Join(t.TempDir(), "state.json"))
	control, err := newControl(cfg, store, m, &fakeBroker{})
	if err != nil {
		t.Fatal(err)
	}
	a := &api{cfg: cfg, manager: m, core: fakeCore{}, started: time.Now(), control: control, audit: audit}
	srv := httptest.NewServer(a.handler(fstest.MapFS{}))
	defer srv.Close()
	call := func(role, method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+signToken(cfg, role+"-user", role, time.Hour, time.Now()))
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
	again, _ := openAudit(audit.path)
	if len(again.List()) != len(audit.List()) {
		t.Fatal("the audit log was not reread")
	}
}

func TestTracerAndSlowSubscribers(t *testing.T) {
	mo := newMonitor(&Tracer{})
	if _, err := mo.tracer.Start("", ""); err == nil {
		t.Fatal("a trace of everything was accepted")
	}
	tr, _ := mo.tracer.Start("c1", "")
	byTopic, _ := mo.tracer.Start("", "a/+")
	mo.tracer.Publish(Message{ClientID: "c1", Topic: "z", Payload: bytes.Repeat([]byte("x"), 1000)})
	mo.tracer.Publish(Message{ClientID: "c2", Topic: "a/b"})
	got, _ := mo.tracer.Entries(tr.ID, 0)
	if len(got) != 1 || got[0].Size != 1000 || len(got[0].Detail) != previewBytes {
		t.Fatalf("%+v", got)
	}
	if got, _ := mo.tracer.Entries(byTopic.ID, 0); len(got) != 1 || got[0].ClientID != "c2" {
		t.Fatalf("%+v", got)
	}
	for range traceKeep + 10 {
		mo.tracer.Publish(Message{ClientID: "c1", Topic: "z"})
	}
	if got, _ := mo.tracer.Entries(tr.ID, 0); len(got) != traceKeep {
		t.Fatal(len(got))
	}
	now := time.Now()
	sample := func(queued uint64) brokerSample {
		return brokerSample{Clients: []seenClient{{ClientID: "c1", Queued: queued}}}
	}
	mo.Observe(sample(5), now)
	if len(mo.Slow()) != 0 {
		t.Fatal("one busy sample is not slowness")
	}
	mo.Observe(sample(9), now.Add(sampleEvery))
	if s := mo.Slow(); len(s) != 1 || !s[0].Active || s[0].PeakQueued != 9 || s[0].BacklogSeconds < 2 {
		t.Fatalf("%+v", s)
	}
	mo.Observe(sample(0), now.Add(2*sampleEvery))
	if s := mo.Slow(); len(s) != 1 || s[0].Active {
		t.Fatalf("%+v", s)
	}
	mo.Observe(brokerSample{}, now.Add(time.Hour))
	got, _ = mo.tracer.Entries(tr.ID, 0)
	if last := got[len(got)-1]; last.Event != "disconnected" {
		t.Fatal(last.Event)
	}
}

func TestStompFrames(t *testing.T) {
	raw := encodeStomp("SEND", []byte("a\x00b"), "destination", "x:y\nz")
	f, err := readStomp(bufio.NewReader(bytes.NewReader(append([]byte("\n\n"), raw...))))
	if err != nil || f.command != "SEND" || f.headers["destination"] != "x:y\nz" || string(f.body) != "a\x00b" {
		t.Fatalf("%v %+v", err, f)
	}
	for _, bad := range []string{"SEND\ncontent-length:99999999\n\n", "SEND\n\n" + strings.Repeat("a", maxStompFrame+1), "SEND\nnocolon\n\n\x00"} {
		if _, err := readStomp(bufio.NewReader(strings.NewReader(bad))); err == nil {
			t.Fatalf("%.30q was accepted", bad)
		}
	}
}

func TestCoAPCodec(t *testing.T) {
	m := coapMessage{kind: coapCON, code: codePOST, id: 7, token: []byte{1, 2}, payload: []byte("p"),
		options: []coapOption{{optURIPath, []byte("mqtt")}, {optURIPath, bytes.Repeat([]byte("a"), 300)}, {optURIQuery, []byte("u=bob")}}}
	got, err := parseCoAP(m.marshal())
	a, _ := json.Marshal([]any{m.kind, m.code, m.id, m.token, m.payload})
	b, _ := json.Marshal([]any{got.kind, got.code, got.id, got.token, got.payload})
	if err != nil || !bytes.Equal(a, b) || len(got.options) != 3 || len(got.options[1].value) != 300 || string(got.options[2].value) != "u=bob" {
		t.Fatalf("%v %+v", err, got)
	}
	// Truncations and junk must fail or parse, never panic.
	raw := m.marshal()
	for i := range raw {
		parseCoAP(raw[:i])
	}
	for _, bad := range [][]byte{{0x49, 1, 0, 0}, {0x40, 1, 0, 0, 0xF0}, {0x40, 1, 0, 0, 0xFF}, {0x40, 1, 0, 0, 0x15}} {
		if _, err := parseCoAP(bad); err == nil {
			t.Fatalf("%x was accepted", bad)
		}
	}
}
