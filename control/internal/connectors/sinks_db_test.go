package connectors

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	pgx "github.com/jackc/pgx/v5"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"blood-mqtt/control/internal/config"
)

// Real delivery to the database sinks; see sinks_test.go.

func until(t *testing.T, ctx context.Context, f func() error) {
	t.Helper()
	for err := f(); err != nil; err = f() {
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// fetch returns the body of a request, which must answer 2xx.
func fetch(t *testing.T, method, target, auth string, body []byte) (string, error) {
	t.Helper()
	req, err := http.NewRequest(method, target, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode/100 != 2 {
		return "", &url.Error{Op: method, URL: target, Err: io.ErrUnexpectedEOF}
	}
	return string(out), nil
}

func TestMySQLSink(t *testing.T) {
	raw := sinkURL(t, "MYSQL")
	ctx := testCtx(t)
	u, _ := url.Parse(raw)
	pass, _ := u.User.Password()
	db, err := sql.Open("mysql", u.User.Username()+":"+pass+"@tcp("+u.Host+")"+u.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	until(t, ctx, func() error { return db.PingContext(ctx) })
	for _, q := range []string{"DROP TABLE IF EXISTS bloodmqtt_it", "CREATE TABLE bloodmqtt_it(topic text, payload text)"} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	deliver(t, config.Bridge{Kind: "mysql", URL: raw, Target: "bloodmqtt_it"}, "hello")
	var got string
	if err := db.QueryRow("SELECT payload FROM bloodmqtt_it WHERE topic='it/a'").Scan(&got); err != nil {
		t.Fatal(err)
	}
	want(t, got)
}

func TestTimescaleSink(t *testing.T) {
	raw := sinkURL(t, "TIMESCALE")
	ctx := testCtx(t)
	var c *pgx.Conn
	until(t, ctx, func() (err error) { c, err = pgx.Connect(ctx, raw); return })
	defer c.Close(ctx)
	// The image restarts once while it sets up.
	until(t, ctx, func() error {
		_, err := c.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS timescaledb; DROP TABLE IF EXISTS bloodmqtt_it; CREATE TABLE bloodmqtt_it(time timestamptz NOT NULL, topic text, payload text); SELECT create_hypertable('bloodmqtt_it','time')")
		if err != nil {
			c, _ = pgx.Connect(ctx, raw)
		}
		return err
	})
	deliver(t, config.Bridge{Kind: "timescaledb", URL: raw, Target: "bloodmqtt_it"}, "hello")
	var got string
	if err := c.QueryRow(ctx, "SELECT payload FROM bloodmqtt_it WHERE topic='it/a' AND time > now() - interval '1 minute'").Scan(&got); err != nil {
		t.Fatal(err)
	}
	want(t, got)
}

func TestMongoSink(t *testing.T) {
	raw := sinkURL(t, "MONGO")
	ctx := testCtx(t)
	c, err := mongo.Connect(options.Client().ApplyURI(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Disconnect(ctx)
	until(t, ctx, func() error { return c.Ping(ctx, nil) })
	coll := c.Database("bloodmqtt").Collection("it")
	if err := coll.Drop(ctx); err != nil {
		t.Fatal(err)
	}
	deliver(t, config.Bridge{Kind: "mongodb", URL: raw, Target: "it"}, "hello")
	var got struct{ Payload string }
	if err := coll.FindOne(ctx, bson.M{"topic": "it/a"}).Decode(&got); err != nil {
		t.Fatal(err)
	}
	want(t, got.Payload)
}

func TestClickHouseSink(t *testing.T) {
	raw := sinkURL(t, "CLICKHOUSE")
	ctx := testCtx(t)
	u, _ := url.Parse(raw)
	pass, _ := u.User.Password()
	query := func(q string) (out string, err error) {
		return fetch(t, http.MethodPost, "http://"+u.Host+"/?"+url.Values{"user": {u.User.Username()}, "password": {pass}}.Encode(), "", []byte(q))
	}
	until(t, ctx, func() error {
		_, err := query("CREATE TABLE IF NOT EXISTS bloodmqtt_it(topic String, payload String) ENGINE=Memory")
		return err
	})
	deliver(t, config.Bridge{Kind: "clickhouse", URL: raw, Target: "bloodmqtt_it"}, "hello")
	got, err := query("SELECT payload FROM bloodmqtt_it WHERE topic='it/a'")
	if err != nil {
		t.Fatal(err)
	}
	want(t, strings.TrimSpace(got))
}

func TestInfluxSink(t *testing.T) {
	raw := sinkURL(t, "INFLUX")
	ctx := testCtx(t)
	u, _ := url.Parse(raw)
	auth := "Token " + u.User.Username()
	until(t, ctx, func() error {
		_, err := fetch(t, http.MethodGet, "http://"+u.Host+"/api/v2/buckets?name=bloodmqtt&org=bloodmqtt", auth, nil)
		return err
	})
	deliver(t, config.Bridge{Kind: "influxdb", URL: raw, Target: "bloodmqtt"}, "21.5")
	req, _ := http.NewRequest(http.MethodPost, "http://"+u.Host+"/api/v2/query?org=bloodmqtt",
		strings.NewReader(`from(bucket:"bloodmqtt") |> range(start:-5m) |> filter(fn:(r) => r.topic == "it/a" and r._field == "value")`))
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/vnd.flux")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(out), "21.5") {
		t.Fatalf("not stored: %s", out)
	}
}

func testSearch(t *testing.T, kind, env string) {
	raw := sinkURL(t, env)
	ctx := testCtx(t)
	until(t, ctx, func() error { _, err := fetch(t, http.MethodGet, raw, "", nil); return err })
	deliver(t, config.Bridge{Kind: kind, URL: raw, Target: "bloodmqtt-it"}, "hello")
	until(t, ctx, func() error {
		out, err := fetch(t, http.MethodGet, raw+"/bloodmqtt-it/_search?q=payload:hello", "", nil)
		if err == nil && !strings.Contains(out, `"it/a"`) {
			err = io.EOF
		}
		return err
	})
}

func TestElasticsearchSink(t *testing.T) { testSearch(t, "elasticsearch", "ELASTICSEARCH") }

func TestOpenSearchSink(t *testing.T) { testSearch(t, "opensearch", "OPENSEARCH") }

func TestS3Sink(t *testing.T) {
	raw := sinkURL(t, "S3")
	ctx := testCtx(t)
	c, err := newS3(config.Bridge{Kind: "s3", URL: raw, Target: "bloodmqtt-it"})
	if err != nil {
		t.Fatal(err)
	}
	s := c.(*s3Sink)
	until(t, ctx, func() error {
		err := s.send(ctx, http.MethodPut, "/bloodmqtt-it", nil)
		if err != nil && strings.Contains(err.Error(), "409") {
			return nil
		}
		return err
	})
	// A topic with characters that need escaping.
	deliver(t, config.Bridge{Kind: "s3", URL: raw, Target: "bloodmqtt-it/pre"}, "hello")
	if err := s.send(ctx, http.MethodPut, "/bloodmqtt-it/"+objectKey("", "a b/+=&$é", time.Now(), "x"), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	// A wrong secret is refused.
	bad, _ := newS3(config.Bridge{Kind: "s3", URL: strings.Replace(raw, "@", "x@", 1), Target: "bloodmqtt-it"})
	if bad.Check(ctx) == nil {
		t.Fatal("a wrong secret was accepted")
	}
}
