package connectors

import (
	"context"
	"encoding/json"
	"net/http"

	"blood-mqtt/control/internal/types"
)

type search struct{ httpSink }

func (s *search) send(ctx context.Context, method, path string, body []byte) error {
	req, err := s.request(ctx, method, s.at(path, s.base.Query()), "application/json", body)
	if err != nil {
		return err
	}
	if s.user != "" {
		req.SetBasicAuth(s.user, s.pass)
	}
	return s.do(req)
}

func (s *search) Send(ctx context.Context, m types.Message) error {
	doc, err := json.Marshal(record(m))
	if err != nil {
		return permanent{err}
	}
	return s.send(ctx, http.MethodPost, "/"+s.cfg.Target+"/_doc", doc)
}

func (s *search) Check(ctx context.Context) error { return s.send(ctx, http.MethodGet, "/", nil) }
