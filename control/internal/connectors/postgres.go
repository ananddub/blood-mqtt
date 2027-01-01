package connectors

import (
	"context"
	"errors"
	"strings"

	pgx "github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

type postgres struct {
	columns string
	pool    *pgxpool.Pool
	table   string
	insert  string
}

func newPostgres(cfg config.Bridge) (Connector, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL url")
	}
	pc.MaxConns = workers
	pc.ConnConfig.ConnectTimeout = sendTimeout
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		return nil, err
	}
	// The table name was checked to be a plain identifier; quoting it would
	// change how its case is read.
	return &postgres{"topic, payload", pool, cfg.Target, "INSERT INTO " + cfg.Target + " (topic, payload) VALUES ($1, $2)"}, nil
}

// newTimescale is the PostgreSQL sink writing (time, topic, payload) rows.
func newTimescale(cfg config.Bridge) (Connector, error) {
	c, err := newPostgres(cfg)
	if err != nil {
		return nil, err
	}
	p := c.(*postgres)
	p.columns = "time, topic, payload"
	p.insert = "INSERT INTO " + cfg.Target + " (time, topic, payload) VALUES (now(), $1, $2)"
	return p, nil
}

func (p *postgres) Send(ctx context.Context, m types.Message) error {
	s, ok := m.Text()
	if !ok || strings.ContainsRune(s, 0) {
		return permanent{errNotText}
	}
	_, err := p.pool.Exec(ctx, p.insert, m.Topic, s)
	var pe *pgconn.PgError
	// Syntax, missing table, constraint and data errors will not heal.
	if errors.As(err, &pe) && (strings.HasPrefix(pe.Code, "42") || strings.HasPrefix(pe.Code, "23") || strings.HasPrefix(pe.Code, "22")) {
		return permanent{err}
	}
	return err
}

// Check connects and reads no rows of the two columns an insert needs.
func (p *postgres) Check(ctx context.Context) error {
	rows, err := p.pool.Query(ctx, "SELECT "+p.columns+" FROM "+p.table+" LIMIT 0", pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		return err
	}
	rows.Close()
	return rows.Err()
}

func (p *postgres) Close() { p.pool.Close() }
