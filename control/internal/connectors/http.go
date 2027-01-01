package connectors

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"blood-mqtt/control/internal/config"
)

type httpSink struct {
	cfg    config.Bridge
	base   *url.URL // without credentials
	user   string
	pass   string
	client *http.Client
}

func newHTTPSink(cfg config.Bridge) (httpSink, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return httpSink{}, errors.New("invalid url")
	}
	s := httpSink{cfg: cfg, client: newWebhook(cfg).client}
	if u.User != nil {
		s.user = u.User.Username()
		s.pass, _ = u.User.Password()
		u.User = nil
	}
	s.base = u
	return s, nil
}

// at is the base URL with more path and query.
func (s *httpSink) at(path string, query url.Values) string {
	u := *s.base
	u.Path = strings.TrimSuffix(u.Path, "/") + path
	u.RawPath = ""
	u.RawQuery = query.Encode()
	return u.String()
}

// do sends a request; a status that retrying cannot fix is permanent.
func (s *httpSink) do(req *http.Request) error {
	for k, v := range s.cfg.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", "blood-mqtt")
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 == 2 {
		return nil
	}
	err = fmt.Errorf("the server answered %d %s", res.StatusCode, strings.ToValidUTF8(string(body[:min(len(body), 160)]), ""))
	if res.StatusCode < 500 && res.StatusCode != 408 && res.StatusCode != 429 {
		return permanent{err}
	}
	return err
}

func (s *httpSink) request(ctx context.Context, method, target, contentType string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, permanent{err}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req, nil
}

func (s *httpSink) Close() { s.client.CloseIdleConnections() }
