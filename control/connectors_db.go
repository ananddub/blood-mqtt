package main

// Database and storage sinks: MySQL, TimescaleDB, MongoDB, ClickHouse,
// InfluxDB, Elasticsearch/OpenSearch and S3-compatible object storage.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// record is a message as a document store keeps it.
func record(m Message) map[string]any {
	doc := map[string]any{"topic": m.Topic, "qos": m.QoS, "clientid": m.ClientID, "timestamp": time.Now().UnixMilli()}
	if s, ok := m.text(); ok {
		doc["payload"] = s
	} else {
		doc["payload"], doc["encoding"] = base64.StdEncoding.EncodeToString(m.Payload), "base64"
	}
	return doc
}

// ---- mysql ----

type mysqlSink struct {
	db     *sql.DB
	table  string
	insert string
}

func newMySQL(cfg BridgeConfig) (Connector, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid url")
	}
	c := mysql.NewConfig()
	c.Net, c.Addr = "tcp", u.Host
	if u.Port() == "" {
		c.Addr = net.JoinHostPort(u.Hostname(), "3306")
	}
	if u.User != nil {
		c.User = u.User.Username()
		c.Passwd, _ = u.User.Password()
	}
	c.DBName = strings.TrimPrefix(u.Path, "/")
	c.Timeout, c.ReadTimeout, c.WriteTimeout = sendTimeout, sendTimeout, sendTimeout
	c.TLSConfig = u.Query().Get("tls") // "", true, skip-verify or preferred
	connector, err := mysql.NewConnector(c)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(workers)
	db.SetMaxIdleConns(workers)
	db.SetConnMaxIdleTime(time.Minute)
	return &mysqlSink{db, cfg.Target, "INSERT INTO " + cfg.Target + " (topic, payload) VALUES (?, ?)"}, nil
}

func (s *mysqlSink) Send(ctx context.Context, m Message) error {
	_, err := s.db.ExecContext(ctx, s.insert, m.Topic, m.Payload)
	var me *mysql.MySQLError
	// Missing table or column, and data that does not fit, will not heal.
	if errors.As(err, &me) && slices.Contains([]uint16{1054, 1062, 1146, 1366, 1406}, me.Number) {
		return permanent{err}
	}
	return err
}

func (s *mysqlSink) Check(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT topic, payload FROM "+s.table+" LIMIT 0")
	if err != nil {
		return err
	}
	return rows.Close()
}

func (s *mysqlSink) Close() { s.db.Close() }

// ---- mongodb ----

type mongoSink struct {
	client *mongo.Client
	coll   *mongo.Collection
}

func newMongo(cfg BridgeConfig) (Connector, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid url")
	}
	db := strings.Trim(u.Path, "/")
	if db == "" {
		return nil, errors.New("the url must name a database: mongodb://host/database")
	}
	// Connect does not dial.
	client, err := mongo.Connect(options.Client().ApplyURI(cfg.URL).SetAppName("blood-mqtt").
		SetMaxPoolSize(workers * 2).SetServerSelectionTimeout(sendTimeout))
	if err != nil {
		return nil, errors.New("invalid MongoDB url")
	}
	return &mongoSink{client, client.Database(db).Collection(cfg.Target)}, nil
}

func (s *mongoSink) Send(ctx context.Context, m Message) error {
	doc := bson.M{"topic": m.Topic, "qos": int32(m.QoS), "clientid": m.ClientID, "timestamp": time.Now()}
	if text, ok := m.text(); ok {
		doc["payload"] = text
	} else {
		doc["payload"] = bson.Binary{Data: m.Payload}
	}
	_, err := s.coll.InsertOne(ctx, doc)
	return err
}

// Check asks for the database's collections, which needs a working login.
func (s *mongoSink) Check(ctx context.Context) error {
	_, err := s.coll.Database().ListCollectionNames(ctx, bson.M{"name": s.coll.Name()})
	return err
}

func (s *mongoSink) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.client.Disconnect(ctx)
}

// ---- shared HTTP ----

type httpSink struct {
	cfg    BridgeConfig
	base   *url.URL // without credentials
	user   string
	pass   string
	client *http.Client
}

func newHTTPSink(cfg BridgeConfig) (httpSink, error) {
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

// ---- clickhouse ----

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

func (s *clickhouse) Send(ctx context.Context, m Message) error {
	row, err := json.Marshal(record(m))
	if err != nil {
		return permanent{err}
	}
	return s.run(ctx, "INSERT INTO "+s.cfg.Target+" FORMAT JSONEachRow", row)
}

func (s *clickhouse) Check(ctx context.Context) error {
	return s.run(ctx, "DESCRIBE TABLE "+s.cfg.Target, nil)
}

// ---- influxdb (v2 write API) ----

type influx struct{ httpSink }

var (
	influxTag    = strings.NewReplacer(`\`, `\\`, ",", `\,`, "=", `\=`, " ", `\ `, "\n", `\ `, "\r", `\ `)
	influxString = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

// line is one point of the measurement "mqtt".
func influxLine(m Message, at time.Time) (string, error) {
	text, ok := m.text()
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

// token is the url's password, or its user when there is no password.
func (s *influx) auth(req *http.Request) {
	token := s.pass
	if token == "" {
		token = s.user
	}
	if token != "" {
		req.Header.Set("Authorization", "Token "+token)
	}
}

func (s *influx) Send(ctx context.Context, m Message) error {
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

// ---- elasticsearch and opensearch ----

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

func (s *search) Send(ctx context.Context, m Message) error {
	doc, err := json.Marshal(record(m))
	if err != nil {
		return permanent{err}
	}
	return s.send(ctx, http.MethodPost, "/"+s.cfg.Target+"/_doc", doc)
}

func (s *search) Check(ctx context.Context) error { return s.send(ctx, http.MethodGet, "/", nil) }

// ---- s3 ----

// s3Sink stores one object per message, path style:
// <bucket>/<prefix>/<topic>/<yyyy/mm/dd>/<time>-<random>.
type s3Sink struct {
	httpSink
	bucket, prefix, region string
}

func newS3(cfg BridgeConfig) (Connector, error) {
	h, err := newHTTPSink(cfg)
	if err != nil {
		return nil, err
	}
	bucket, prefix, _ := strings.Cut(strings.Trim(cfg.Target, "/"), "/")
	region := h.base.Query().Get("region")
	if region == "" {
		region = "us-east-1"
	}
	if h.user == "" || h.pass == "" {
		return nil, errors.New("the url must hold the access key and secret: https://KEY:SECRET@host")
	}
	return &s3Sink{h, bucket, prefix, region}, nil
}

// awsEscape is the URI encoding SigV4 signs: everything but A-Z a-z 0-9 - . _ ~ /
func awsEscape(path string) string {
	var b strings.Builder
	for _, c := range []byte(path) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~/", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// signV4 adds the AWS Signature Version 4 headers for S3. It signs the host,
// every x-amz- header and range.
func signV4(req *http.Request, body []byte, key, secret, region string, at time.Time) {
	sum := sha256.Sum256(body)
	payload := hex.EncodeToString(sum[:])
	date := at.UTC().Format("20060102T150405Z")
	req.Header.Set("x-amz-date", date)
	req.Header.Set("x-amz-content-sha256", payload)
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	names := []string{"host"}
	values := map[string]string{"host": host}
	for name, v := range req.Header {
		lower := strings.ToLower(name)
		if strings.HasPrefix(lower, "x-amz-") || lower == "range" {
			names = append(names, lower)
			values[lower] = strings.TrimSpace(strings.Join(v, ","))
		}
	}
	slices.Sort(names)
	var headers strings.Builder
	for _, n := range names {
		headers.WriteString(n + ":" + values[n] + "\n")
	}
	signed := strings.Join(names, ";")
	query := strings.ReplaceAll(req.URL.Query().Encode(), "+", "%20")
	canonical := strings.Join([]string{req.Method, awsEscape(req.URL.Path), query, headers.String(), signed, payload}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	scope := date[:8] + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + date + "\n" + scope + "\n" + hex.EncodeToString(digest[:])
	k := []byte("AWS4" + secret)
	for _, part := range []string{date[:8], region, "s3", "aws4_request"} {
		k = hmacSHA256(k, part)
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+key+"/"+scope+
		",SignedHeaders="+signed+",Signature="+hex.EncodeToString(hmacSHA256(k, toSign)))
}

func (s *s3Sink) send(ctx context.Context, method, path string, body []byte) error {
	u := *s.base
	u.Path = strings.TrimSuffix(u.Path, "/") + path
	// What is sent must be byte for byte what is signed.
	u.RawPath, u.RawQuery = awsEscape(u.Path), ""
	req, err := s.request(ctx, method, u.String(), "", body)
	if err != nil {
		return err
	}
	for k, v := range s.cfg.Headers {
		req.Header.Set(k, v)
	}
	signV4(req, body, s.user, s.pass, s.region, time.Now())
	signed := s.httpSink
	signed.cfg.Headers = nil // already set, before signing
	return signed.do(req)
}

// objectKey names the object. Dot and empty levels would be folded away by some
// servers, so they become "_".
func objectKey(prefix, topic string, at time.Time, id string) string {
	levels := strings.Split(topic, "/")
	for i, l := range levels {
		if l == "" || l == "." || l == ".." {
			levels[i] = "_"
		}
	}
	key := strings.Join(levels, "/") + "/" + at.UTC().Format("2006/01/02/150405.000000000") + "-" + id
	return joinPrefix(prefix, "/", key)
}

func (s *s3Sink) Send(ctx context.Context, m Message) error {
	id := strings.ToLower(rand.Text()[:8])
	return s.send(ctx, http.MethodPut, "/"+s.bucket+"/"+objectKey(s.prefix, m.Topic, time.Now(), id), m.Payload)
}

func (s *s3Sink) Check(ctx context.Context) error {
	return s.send(ctx, http.MethodHead, "/"+s.bucket, nil)
}
