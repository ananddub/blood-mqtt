package connectors

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"blood-mqtt/control/internal/types"
)

type influx struct{ httpSink }

var (
	influxTag    = strings.NewReplacer(`\`, `\\`, ",", `\,`, "=", `\=`, " ", `\ `, "\n", `\ `, "\r", `\ `)
	influxString = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

// influxLine is one point of the measurement "mqtt".
func influxLine(m types.Message, at time.Time) (string, error) {
	text, ok := m.Text()
	if !ok {
		return "", errNotText
	}
	var b strings.Builder
	b.WriteString("mqtt,topic=" + influxTag.Replace(m.Topic))
	if m.ClientID != "" {
		b.WriteString(",clientid=" + influxTag.Replace(m.ClientID))
	}
	fmt.Fprintf(&b, ` payload="%s",qos=%di`, influxString.Replace(text), m.QoS)
	// A bare number is also stored as one, so it can be graphed.
	if n, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
		b.WriteString(",value=" + strconv.FormatFloat(n, 'f', -1, 64))
	}
	fmt.Fprintf(&b, " %d", at.UnixNano())
	return b.String(), nil
}

// auth sends the token: password, or its user when there is no password.
func (s *influx) auth(req *http.Request) {
	token := s.pass
	if token == "" {
		token = s.user
	}
	if token != "" {
		req.Header.Set("Authorization", "Token "+token)
	}
}

func (s *influx) Send(ctx context.Context, m types.Message) error {
	line, err := influxLine(m, time.Now())
	if err != nil {
		return permanent{err}
	}
	q := url.Values{"org": {s.base.Query().Get("org")}, "bucket": {s.cfg.Target}, "precision": {"ns"}}
	req, err := s.request(ctx, http.MethodPost, s.at("/api/v2/write", q), "text/plain; charset=utf-8", []byte(line))
	if err != nil {
		return err
	}
	s.auth(req)
	return s.do(req)
}

// Check writes no points; the server still checks the token, org and bucket.
func (s *influx) Check(ctx context.Context) error {
	q := url.Values{"org": {s.base.Query().Get("org")}, "name": {s.cfg.Target}}
	req, err := s.request(ctx, http.MethodGet, s.at("/api/v2/buckets", q), "", nil)
	if err != nil {
		return err
	}
	s.auth(req)
	return s.do(req)
}
