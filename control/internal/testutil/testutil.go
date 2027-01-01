// Package testutil holds what the tests of several packages share.
package testutil

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"blood-mqtt/control/internal/config"
)

// Secret is the JWT secret of test configurations.
const Secret = "0123456789abcdef0123456789abcdef"

// Segment is one base64url JSON part of a token.
func Segment(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

// HS256 signs claims with Secret.
func HS256(claims map[string]any) string {
	s := Segment(map[string]string{"alg": "HS256", "typ": "JWT"}) + "." + Segment(claims)
	m := hmac.New(sha256.New, []byte(Secret))
	m.Write([]byte(s))
	return s + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Config is a configuration that only has the secret.
func Config() *config.Config {
	c := &config.Config{}
	c.JWT.Secret = Secret
	return c
}

// Eventually waits up to 10 s for ok.
func Eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
