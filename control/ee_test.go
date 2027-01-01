package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func seg(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hs256(claims map[string]any) string {
	s := seg(map[string]string{"alg": "HS256", "typ": "JWT"}) + "." + seg(claims)
	m := hmac.New(sha256.New, []byte(testSecret))
	m.Write([]byte(s))
	return s + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func testConfig() *Config {
	c := &Config{}
	c.JWT.Secret = testSecret
	return c
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestTopicMatches(t *testing.T) {
	for _, c := range []struct {
		filter, topic string
		want          bool
	}{
		{"a/b", "a/b", true}, {"a/+", "a/b", true}, {"a/+", "a/b/c", false}, {"a/#", "a", true},
		{"a/#", "a/b/c", true}, {"#", "$SYS/x", false}, {"+/x", "$SYS/x", false}, {"a", "a/b", false},
	} {
		if topicMatches(c.filter, c.topic) != c.want {
			t.Errorf("%s ~ %s: want %v", c.filter, c.topic, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := []BridgeConfig{
		{Name: "a", Kind: "webhook", Topic: "#", URL: "http://h/x"},
		{Name: "a", Kind: "kafka", Topic: "#", URL: "kafka://h:9092", Target: "t"},
		{Name: "a", Kind: "rabbitmq", Topic: "#", URL: "amqp://h"},
		{Name: "a", Kind: "postgres", Topic: "#", URL: "postgres://h/db", Target: "t_1"},
		{Name: "a", Kind: "redis", Topic: "#", URL: "redis://h", Mode: "stream", Target: "s"},
		{Name: "a", Kind: "nats", Topic: "#", URL: "nats://h"},
		{Name: "a", Kind: "mqtt", Topic: "#", URL: "tcp://h"},
	}
	for _, b := range ok {
		conn, err := newConnector(b)
		if err != nil {
			t.Errorf("%s: %v", b.Kind, err)
			continue
		}
		conn.Close()
	}
	for _, b := range []BridgeConfig{
		{Name: "..", Kind: "webhook", Topic: "#", URL: "http://h"},
		{Name: "a", Kind: "ftp", Topic: "#", URL: "ftp://h"},
		{Name: "a", Kind: "webhook", Topic: "a/#/b", URL: "http://h"},
		{Name: "a", Kind: "webhook", Topic: "#", URL: "redis://h"},
		{Name: "a", Kind: "postgres", Topic: "#", URL: "postgres://h", Target: "t; drop table x"},
		{Name: "a", Kind: "kafka", Topic: "#", URL: "kafka://h"},
		{Name: "a", Kind: "redis", Topic: "#", URL: "redis://h", Mode: "list"},
		{Name: "a", Kind: "webhook", Topic: "#", URL: "http://h", Headers: map[string]string{"X": "a\r\nB: c"}},
	} {
		if b.validate() == nil {
			t.Errorf("accepted %+v", b)
		}
	}
}

func TestSafeErrorHidesSecrets(t *testing.T) {
	b := BridgeConfig{URL: "https://user:s3cretpw@h.example/hooks/T0KEN123456", Headers: map[string]string{"A": "Bearer zzz"}}
	got := safeError(io.ErrUnexpectedEOF, b) + safeError(errString("Post "+b.URL+": s3cretpw /hooks/T0KEN123456 Bearer zzz"), b)
	for _, s := range []string{"s3cretpw", "T0KEN", "zzz"} {
		if strings.Contains(got, s) {
			t.Errorf("leaked %q: %s", s, got)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestNATSSubject(t *testing.T) {
	if got := natsSubject("p", "a.b//*>"); got != "p.a_b._.__" {
		t.Fatal(got)
	}
}

func TestVerifyAdmin(t *testing.T) {
	now := time.Now()
	good := map[string]any{"sub": "x", "role": "admin", "exp": now.Unix() + 60}
	if err := verifyAdmin(hs256(good), testConfig(), now); err != nil {
		t.Fatal(err)
	}
	if verifyAdmin(hs256(map[string]any{"sub": "x", "role": "mqtt", "exp": now.Unix() + 60}), testConfig(), now) != errForbidden {
		t.Error("mqtt role is not admin")
	}
	for name, tok := range map[string]string{
		"expired": hs256(map[string]any{"sub": "x", "role": "admin", "exp": now.Unix() - 1}),
		"no exp":  hs256(map[string]any{"sub": "x", "role": "admin"}),
		"aud":     hs256(map[string]any{"sub": "x", "role": "admin", "exp": now.Unix() + 60, "aud": "other"}),
		"none":    seg(map[string]string{"alg": "none"}) + "." + seg(good) + ".",
		"tamper":  hs256(good) + "x",
	} {
		if verifyAdmin(tok, testConfig(), now) == nil {
			t.Error("accepted", name)
		}
	}
}

func TestSaveKeepsOtherSettingsAndNotTheEnvSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(path, []byte("[admin]\nport = 9000\n[jwt]\nsecret = \"\"\n[custom]\nk = 1\n"), 0o600)
	t.Setenv(jwtSecretEnv, testSecret)
	b := BridgeConfig{Name: "w", Kind: "webhook", Topic: "a/#", URL: "http://h", Headers: map[string]string{"X-A": "1"}}
	if err := saveBridges(path, []BridgeConfig{b}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), testSecret) || !strings.Contains(string(raw), "[custom]") {
		t.Fatal(string(raw))
	}
	c, err := loadConfig(path)
	if err != nil || c.Admin.Port != 9000 || len(c.Bridges) != 1 || c.Bridges[0].Headers["X-A"] != "1" {
		t.Fatal(c, err)
	}
	if err := saveBridges(path, nil); err != nil {
		t.Fatal(err)
	}
	if c, _ = loadConfig(path); len(c.Bridges) != 0 {
		t.Fatal("not removed")
	}
}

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

	var saved []BridgeConfig
	m, _ := NewManager(nil, func(b []BridgeConfig) error { saved = b; return nil })
	defer m.Close()
	a := &api{cfg: testConfig(), manager: m, core: fakeCore{}, started: time.Now()}
	srv := httptest.NewServer(a.handler(fstest.MapFS{"index.html": {Data: []byte("<html>dash</html>")}}))
	defer srv.Close()

	token := hs256(map[string]any{"sub": "x", "role": "admin", "exp": time.Now().Unix() + 60})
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
	m.Publish(Message{Topic: "a/1", Payload: []byte("hi")})
	m.Publish(Message{Topic: "b", Payload: []byte("no")})
	eventually(t, "delivery", func() bool { return m.Views()[0].Forwarded == 1 })
	fail.Store(true)
	m.Publish(Message{Topic: "a/1", Payload: []byte("hi")})
	eventually(t, "failure", func() bool { return m.Views()[0].Failed == 1 })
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
