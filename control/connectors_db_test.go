package main

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The "GET object" example of the AWS Signature Version 4 documentation for S3.
func TestSignV4(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	signV4(req, nil, "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1",
		time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	const want = "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature="+want) {
		t.Fatal(got)
	}
}

func TestInfluxLine(t *testing.T) {
	got, err := influxLine(Message{Topic: "a b,c=d", Payload: []byte(`say "hi"`), QoS: 1}, time.Unix(1, 5))
	if want := `mqtt,topic=a\ b\,c\=d payload="say \"hi\"",qos=1i 1000000005`; err != nil || got != want {
		t.Fatal(got, err)
	}
	got, _ = influxLine(Message{Topic: "t", Payload: []byte("21.5"), ClientID: "x\ny"}, time.Unix(0, 1))
	if want := `mqtt,topic=t,clientid=x\ y payload="21.5",qos=0i,value=21.5 1`; got != want {
		t.Fatal(got)
	}
}

func TestObjectKeyAndValidation(t *testing.T) {
	if got := objectKey("p", "a/../b", time.Unix(0, 0), "id"); got != "p/a/_/b/1970/01/01/000000.000000000-id" {
		t.Fatal(got)
	}
	good := []BridgeConfig{
		{Kind: "mysql", URL: "mysql://u:p@h/db", Target: "t"},
		{Kind: "timescaledb", URL: "postgres://h/db", Target: "t"},
		{Kind: "mongodb", URL: "mongodb://h:27017/db", Target: "c"},
		{Kind: "clickhouse", URL: "http://h:8123", Target: "db.t"},
		{Kind: "influxdb", URL: "http://tok@h:8086?org=o", Target: "b"},
		{Kind: "elasticsearch", URL: "http://h:9200", Target: "mqtt"},
		{Kind: "opensearch", URL: "https://h:9200", Target: "mqtt"},
		{Kind: "s3", URL: "http://k:s@h:9000", Target: "bucket/pre"},
	}
	for _, b := range good {
		b.Name = "x"
		c, err := newConnector(b)
		if err != nil {
			t.Fatal(b.Kind, err)
		}
		c.Close()
		if b.Kind == "influxdb" {
			continue // bucket names are free text, and sent URL-encoded
		}
		b.Target = "Robert'); DROP TABLE x;--"
		if b.validate() == nil {
			t.Fatal(b.Kind, "accepted a bad target")
		}
	}
}
