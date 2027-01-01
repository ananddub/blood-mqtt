package connectors

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

type webhook struct {
	cfg    config.Bridge
	client *http.Client
}

func newWebhook(cfg config.Bridge) *webhook {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = workers * 2
	return &webhook{cfg, &http.Client{
		Transport: t,
		// A redirect would turn the POST into a GET, or leak the headers.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (w *webhook) post(ctx context.Context, m types.Message, test bool) error {
	body := map[string]any{"bridge": w.cfg.Name, "topic": m.Topic}
	if s, ok := m.Text(); ok {
		body["payload"] = s
	} else {
		body["payload"], body["encoding"] = base64.StdEncoding.EncodeToString(m.Payload), "base64"
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return permanent{err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.cfg.URL, bytes.NewReader(raw))
	if err != nil {
		return permanent{err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "blood-mqtt")
	for k, v := range w.cfg.Headers {
		if strings.EqualFold(k, "Host") {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	if test {
		req.Header.Set("X-Blood-MQTT-Test", "true")
	}
	res, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 != 2 {
		err := fmt.Errorf("the endpoint answered %d", res.StatusCode)
		if res.StatusCode < 500 && res.StatusCode != 408 && res.StatusCode != 429 {
			return permanent{err}
		}
		return err
	}
	return nil
}

func (w *webhook) Send(ctx context.Context, m types.Message) error { return w.post(ctx, m, false) }

func (w *webhook) Check(ctx context.Context) error {
	return w.post(ctx, types.Message{Topic: "blood-mqtt/test", Payload: []byte("test")}, true)
}

func (w *webhook) Close() { w.client.CloseIdleConnections() }
