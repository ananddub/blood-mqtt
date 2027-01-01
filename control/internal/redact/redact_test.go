package redact

import (
	"io"
	"strings"
	"testing"

	"blood-mqtt/control/internal/config"
)

func TestSafeErrorHidesSecrets(t *testing.T) {
	b := config.Bridge{URL: "https://user:s3cretpw@h.example/hooks/T0KEN123456", Headers: map[string]string{"A": "Bearer zzz"}}
	got := Error(io.ErrUnexpectedEOF, b.URL, b.Headers) + Error(errString("Post "+b.URL+": s3cretpw /hooks/T0KEN123456 Bearer zzz"), b.URL, b.Headers)
	for _, s := range []string{"s3cretpw", "T0KEN", "zzz"} {
		if strings.Contains(got, s) {
			t.Errorf("leaked %q: %s", s, got)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }
