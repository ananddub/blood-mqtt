// Package observability is the OTLP exporter, tracer, slow subscribers and audit log.
package observability

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"blood-mqtt/control/internal/types"
)

// An OpenTelemetry exporter speaking OTLP over HTTP with JSON: broker and bridge
// metrics, and spans for a sample of published messages and their deliveries.

// publicOTel hides the values of the exporter's headers.
func PublicOTel(c OTelConfig) OTelConfig {
	c.Headers = maps.Clone(c.Headers)
	for k := range c.Headers {
		c.Headers[k] = types.Hidden
	}
	return c
}

// OTelConfig is the body of PUT /api/otel.
type OTelConfig struct {
	Enabled bool `json:"enabled"`
	// Endpoint is the collector's base URL; /v1/metrics and /v1/traces are added.
	Endpoint    string            `json:"endpoint"`
	Headers     map[string]string `json:"headers,omitempty"`
	Interval    int               `json:"interval_seconds" validate:"omitempty,min=1,max=3600"`
	SampleRatio float64           `json:"sample_ratio" validate:"min=0,max=1"`
	Service     string            `json:"service_name" validate:"maxbytes=128"`
}

func (c *OTelConfig) Validate() error {
	if c.Interval == 0 {
		c.Interval = 15
	}
	if c.Service == "" {
		c.Service = "blood-mqtt"
	}
	if c.Interval < 1 || c.Interval > 3600 || c.SampleRatio < 0 || c.SampleRatio > 1 || len(c.Service) > 128 {
		return errors.New("interval_seconds is 1 to 3600 and sample_ratio 0 to 1")
	}
	if c.Enabled || c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" {
			return errors.New("the endpoint must be an http(s) URL of an OTLP collector; put credentials in headers")
		}
	}
	for k, v := range c.Headers {
		if !types.HeaderNamePattern.MatchString(k) || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("invalid header")
		}
	}
	return nil
}

type otlpSpan struct {
	TraceID string         `json:"traceId"`
	SpanID  string         `json:"spanId"`
	Parent  string         `json:"parentSpanId,omitempty"`
	Name    string         `json:"name"`
	Kind    int            `json:"kind"`
	Start   string         `json:"startTimeUnixNano"`
	End     string         `json:"endTimeUnixNano"`
	Attrs   []otlpKeyValue `json:"attributes"`
	Status  map[string]any `json:"status,omitempty"`
}

type otlpKeyValue struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

func attr(k string, v any) otlpKeyValue {
	switch x := v.(type) {
	case string:
		return otlpKeyValue{k, map[string]any{"stringValue": x}}
	default:
		// 64-bit integers are strings in OTLP JSON.
		return otlpKeyValue{k, map[string]any{"intValue": fmt.Sprint(x)}}
	}
}

// maxSpans bounds what waits for the next export.
const maxSpans = 2048

type OTel struct {
	client *http.Client
	// metrics reads the current numbers.
	metrics func() []Metric
	started time.Time

	mu        sync.Mutex
	cfg       OTelConfig
	spans     []otlpSpan
	dropped   uint64
	exports   uint64
	lastError string
	changed   chan struct{}
}

type Metric struct {
	Name  string
	Value uint64
	// sum is a counter that only grows; the rest are gauges.
	Sum bool
}

func NewOTel(cfg OTelConfig, metrics func() []Metric) *OTel {
	_ = cfg.Validate()
	return &OTel{cfg: cfg, metrics: metrics, started: time.Now(), changed: make(chan struct{}, 1),
		client: &http.Client{Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (o *OTel) Configure(c OTelConfig) {
	o.mu.Lock()
	o.cfg, o.lastError = c, ""
	if !c.Enabled {
		o.spans = nil
	}
	o.mu.Unlock()
	select {
	case o.changed <- struct{}{}:
	default:
	}
}

func (o *OTel) Config() OTelConfig {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cfg
}

// Status is what the API shows of the exporter.
func (o *OTel) Status() map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	return map[string]any{"exports": o.exports, "dropped_spans": o.dropped, "queued_spans": len(o.spans), "last_error": o.lastError}
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (o *OTel) add(s otlpSpan) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.spans) >= maxSpans {
		o.dropped++
		return
	}
	o.spans = append(o.spans, s)
}

func nanos(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

// Sample picks the messages to trace; nil is one that is not.
func (o *OTel) Sample() *types.SpanRef {
	c := o.Config()
	if !c.Enabled || mrand.Float64() >= c.SampleRatio {
		return nil
	}
	return &types.SpanRef{TraceID: randomHex(16), SpanID: randomHex(8)}
}

// Published records a sampled publish, handled since start.
func (o *OTel) Published(ref *types.SpanRef, m types.Message, start time.Time) {
	if ref == nil {
		return
	}
	o.add(otlpSpan{TraceID: ref.TraceID, SpanID: ref.SpanID, Name: "mqtt.publish", Kind: 5, Start: nanos(start), End: nanos(time.Now()),
		Attrs: []otlpKeyValue{attr("messaging.system", "mqtt"), attr("messaging.destination.name", m.Topic),
			attr("messaging.client.id", m.ClientID), attr("messaging.message.body.size", len(m.Payload)), attr("mqtt.qos", int(m.QoS))}})
}

// Delivered records one bridge delivery under the publish it came from.
func (o *OTel) Delivered(ref *types.SpanRef, bridge, kind, failure string, start time.Time) {
	s := otlpSpan{TraceID: ref.TraceID, SpanID: randomHex(8), Parent: ref.SpanID, Name: "bridge.deliver", Kind: 4,
		Start: nanos(start), End: nanos(time.Now()), Attrs: []otlpKeyValue{attr("bridge.name", bridge), attr("bridge.kind", kind)}}
	if failure != "" {
		s.Status = map[string]any{"code": 2, "message": failure}
	}
	o.add(s)
}

func (o *OTel) post(ctx context.Context, c OTelConfig, path string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.Endpoint, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid endpoint")
	}
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := o.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // without the URL and what it may hold
		}
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("the collector answered %d to %s", res.StatusCode, path)
	}
	return nil
}

// Export sends the metrics and whatever spans wait.
func (o *OTel) Export(ctx context.Context) error {
	o.mu.Lock()
	c, spans := o.cfg, o.spans
	o.spans = nil
	o.mu.Unlock()
	if !c.Enabled {
		return nil
	}
	resource := map[string]any{"attributes": []otlpKeyValue{attr("service.name", c.Service)}}
	scope := map[string]any{"name": "blood-mqtt"}
	now := nanos(time.Now())
	var list []map[string]any
	for _, m := range o.metrics() {
		point := map[string]any{"timeUnixNano": now, "asInt": strconv.FormatUint(m.Value, 10)}
		if m.Sum {
			point["startTimeUnixNano"] = nanos(o.started)
			// Temporality 2 is cumulative.
			list = append(list, map[string]any{"name": m.Name, "sum": map[string]any{"dataPoints": []any{point}, "aggregationTemporality": 2, "isMonotonic": true}})
		} else {
			list = append(list, map[string]any{"name": m.Name, "gauge": map[string]any{"dataPoints": []any{point}}})
		}
	}
	err := o.post(ctx, c, "/v1/metrics", map[string]any{"resourceMetrics": []any{map[string]any{
		"resource": resource, "scopeMetrics": []any{map[string]any{"scope": scope, "metrics": list}}}}})
	if len(spans) > 0 {
		err = errors.Join(err, o.post(ctx, c, "/v1/traces", map[string]any{"resourceSpans": []any{map[string]any{
			"resource": resource, "scopeSpans": []any{map[string]any{"scope": scope, "spans": spans}}}}}))
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err != nil {
		o.lastError = err.Error()
		o.dropped += uint64(len(spans))
	} else {
		o.lastError = ""
		o.exports++
	}
	return err
}

// Run exports on the configured interval until ctx ends.
func (o *OTel) Run(ctx context.Context) {
	for {
		c := o.Config()
		select {
		case <-ctx.Done():
			return
		case <-o.changed:
		case <-time.After(time.Duration(c.Interval) * time.Second):
			_ = o.Export(ctx)
		}
	}
}
