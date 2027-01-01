package config

import (
	"errors"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"blood-mqtt/control/internal/types"
)

// Bridge is one [[bridges]] entry and the body of POST /api/bridges.
type Bridge struct {
	Name  string `toml:"name" json:"name" validate:"required,maxbytes=64"`
	Kind  string `toml:"kind" json:"kind" validate:"required"`
	Topic string `toml:"topic" json:"topic"`
	// URL may hold a password, so it is never returned or logged.
	URL string `toml:"url" json:"url" validate:"required"`
	// Target: kafka topic, postgres table, rabbitmq exchange, redis
	// channel prefix or key, nats subject prefix, mqtt topic prefix.
	Target  string            `toml:"target,omitempty" json:"target"`
	Mode    string            `toml:"mode,omitempty" json:"mode,omitempty"` // redis: publish, stream, list
	Headers map[string]string `toml:"headers,omitempty" json:"headers,omitempty"`
}

var (
	tableName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	kafkaTopic = regexp.MustCompile(`^[A-Za-z0-9._-]{1,249}$`)
	indexName  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,254}$`)
	bucketPath = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/[A-Za-z0-9_-]+)*/?$`)
)

var urlSchemes = map[string][]string{
	"webhook":  {"http", "https"},
	"kafka":    {"kafka", "kafkas"},
	"rabbitmq": {"amqp", "amqps"},
	"postgres": {"postgres", "postgresql"},
	"redis":    {"redis", "rediss"},
	"nats":     {"nats", "tls"},
	"mqtt":     {"mqtt", "mqtts", "tcp", "ssl"},

	"mysql":         {"mysql"},
	"timescaledb":   {"postgres", "postgresql"},
	"mongodb":       {"mongodb", "mongodb+srv"},
	"clickhouse":    {"http", "https"},
	"influxdb":      {"http", "https"},
	"elasticsearch": {"http", "https"},
	"opensearch":    {"http", "https"},
	"s3":            {"http", "https"},
}

func (b Bridge) Validate() error {
	if !types.NamePattern.MatchString(b.Name) || b.Name == "." || b.Name == ".." {
		return errors.New("the name must be 1 to 64 letters, digits, '_', '-' or '.'")
	}
	schemes, ok := urlSchemes[b.Kind]
	if !ok {
		return errors.New("kind must be one of " + strings.Join(slices.Sorted(maps.Keys(urlSchemes)), ", "))
	}
	// Without a filter a bridge gets only what rules send it.
	if b.Topic != "" && !types.ValidFilter(b.Topic) {
		return errors.New("invalid topic filter")
	}
	u, err := url.Parse(b.URL)
	if err != nil || u.Host == "" || !slices.Contains(schemes, u.Scheme) {
		return errors.New("the url does not fit this kind of bridge (" + strings.Join(schemes, ", ") + ")")
	}
	switch b.Kind {
	case "postgres", "timescaledb", "mysql":
		if !tableName.MatchString(b.Target) {
			return errors.New("target must be a plain table name")
		}
	case "clickhouse":
		for _, part := range strings.SplitN(b.Target, ".", 2) {
			if !tableName.MatchString(part) {
				return errors.New("target must be a table or database.table")
			}
		}
	case "mongodb":
		if !tableName.MatchString(b.Target) {
			return errors.New("target must be a collection name")
		}
		if strings.Trim(u.Path, "/") == "" {
			return errors.New("the url must name a database: mongodb://host/database")
		}
	case "influxdb":
		if b.Target == "" || u.Query().Get("org") == "" {
			return errors.New("target must be the bucket and the url must have ?org=")
		}
	case "elasticsearch", "opensearch":
		if !indexName.MatchString(b.Target) {
			return errors.New("target must be an index name in lower case")
		}
	case "s3":
		if !bucketPath.MatchString(b.Target) {
			return errors.New("target must be bucket or bucket/prefix")
		}
		if u.User == nil {
			return errors.New("the url must hold the access key and secret: https://KEY:SECRET@host")
		}
	case "kafka":
		if !kafkaTopic.MatchString(b.Target) {
			return errors.New("target must be a Kafka topic name")
		}
	case "redis":
		switch b.Mode {
		case "", "publish":
		case "stream", "list":
			if b.Target == "" {
				return errors.New("target must be the stream or list key")
			}
		default:
			return errors.New("mode must be publish, stream or list")
		}
	case "nats", "mqtt":
		if strings.ContainsAny(b.Target, "+#*> \t\r\n\x00") {
			return errors.New("the target prefix must not hold wildcards or spaces")
		}
	}
	for k, v := range b.Headers {
		if !types.HeaderNamePattern.MatchString(k) || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("invalid header")
		}
	}
	return nil
}
