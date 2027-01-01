package connectors

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

// Database and storage sinks: MySQL, TimescaleDB, MongoDB, ClickHouse,
// InfluxDB, Elasticsearch/OpenSearch and S3-compatible object storage.

type mysqlSink struct {
	db     *sql.DB
	table  string
	insert string
}

func newMySQL(cfg config.Bridge) (Connector, error) {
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

func (s *mysqlSink) Send(ctx context.Context, m types.Message) error {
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
