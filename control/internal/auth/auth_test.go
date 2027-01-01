package auth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"blood-mqtt/control/internal/testutil"
)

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
	hash, _ := HashPassword("correct horse")
	backends, users := []Backend{{Type: "builtin"}, {Type: "jwt"}, {Type: "http", URL: hook.URL}},
		[]User{{"bob", hash}}
	a := NewAuthenticator(testutil.Config(), func() ([]Backend, []User) { return backends, users })
	token := testutil.HS256(map[string]any{"sub": "dev", "role": "mqtt", "exp": time.Now().Unix() + 60})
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
	srv := httptest.NewServer(a.Handler("tok"))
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

func TestRestoreSecretsSameHost(t *testing.T) {
	a := Backend{Type: "postgres", URL: "postgres://u:first@db/one"}
	b := Backend{Type: "postgres", URL: "postgres://u:second@db/two"}
	stored := []Backend{a, b}
	RestoreSecrets(stored, nil)
	shown := PublicBackends(stored)

	kept := []Backend{shown[1]} // the first one is removed
	RestoreSecrets(kept, stored)
	if kept[0].URL != b.URL {
		t.Fatalf("kept backend got %q", kept[0].URL)
	}
}

func TestVerifyAdmin(t *testing.T) {
	now := time.Now()
	good := map[string]any{"sub": "x", "role": "admin", "exp": now.Unix() + 60}
	if err := verifyAdmin(testutil.HS256(good), testutil.Config(), now); err != nil {
		t.Fatal(err)
	}
	if verifyAdmin(testutil.HS256(map[string]any{"sub": "x", "role": "mqtt", "exp": now.Unix() + 60}), testutil.Config(), now) != errForbidden {
		t.Error("mqtt role is not admin")
	}
	for name, tok := range map[string]string{
		"expired": testutil.HS256(map[string]any{"sub": "x", "role": "admin", "exp": now.Unix() - 1}),
		"no exp":  testutil.HS256(map[string]any{"sub": "x", "role": "admin"}),
		"aud":     testutil.HS256(map[string]any{"sub": "x", "role": "admin", "exp": now.Unix() + 60, "aud": "other"}),
		"none":    testutil.Segment(map[string]string{"alg": "none"}) + "." + testutil.Segment(good) + ".",
		"tamper":  testutil.HS256(good) + "x",
	} {
		if verifyAdmin(tok, testutil.Config(), now) == nil {
			t.Error("accepted", name)
		}
	}
}
