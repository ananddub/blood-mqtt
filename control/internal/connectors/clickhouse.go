package connectors

import (
	"context"
	"encoding/json"
	"net/http"

	"blood-mqtt/control/internal/types"
)

type clickhouse struct{ httpSink }

func (s *clickhouse) run(ctx context.Context, query string, body []byte) error {
	q := s.base.Query()
	q.Set("query", query)
	q.Set("input_format_skip_unknown_fields", "1")
	req, err := s.request(ctx, http.MethodPost, s.at("/", q), "application/x-ndjson", body)
	if err != nil {
		return err
	}
	if s.user != "" {
		req.Header.Set("X-ClickHouse-User", s.user)
		req.Header.Set("X-ClickHouse-Key", s.pass)
	}
	return s.do(req)
}

func (s *clickhouse) Send(ctx context.Context, m types.Message) error {
	row, err := json.Marshal(record(m))
	if err != nil {
		return permanent{err}
	}
	return s.run(ctx, "INSERT INTO "+s.cfg.Target+" FORMAT JSONEachRow", row)
}

func (s *clickhouse) Check(ctx context.Context) error {
	return s.run(ctx, "DESCRIBE TABLE "+s.cfg.Target, nil)
}
