package connectors

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

// s3Sink stores one object per message, path style:
// <bucket>/<prefix>/<topic>/<yyyy/mm/dd>/<time>-<random>.
type s3Sink struct {
	httpSink
	bucket, prefix, region string
}

func newS3(cfg config.Bridge) (Connector, error) {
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

func (s *s3Sink) Send(ctx context.Context, m types.Message) error {
	id := strings.ToLower(rand.Text()[:8])
	return s.send(ctx, http.MethodPut, "/"+s.bucket+"/"+objectKey(s.prefix, m.Topic, time.Now(), id), m.Payload)
}

func (s *s3Sink) Check(ctx context.Context) error {
	return s.send(ctx, http.MethodHead, "/"+s.bucket, nil)
}
