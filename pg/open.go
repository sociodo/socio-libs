package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

// DefaultMaxConnIdleTime is how long an unused connection stays in the pool.
//
// Shorter than the server's idle_session_timeout, if it has one: a server that
// cuts sessions idle for ten minutes leaves dead connections in a pool that
// keeps them for thirty (pgx's default), and the next query through one fails
// with SQLSTATE 57P05. That happened in production; closing them first, on the
// pool's side, is what fixed it.
const DefaultMaxConnIdleTime = 5 * time.Minute

// Config describes the pool. Build it from wherever the application keeps its
// settings; this package never reads the environment.
type Config struct {
	// URL is a postgres:// URL or a keyword/value connection string. pgxpool
	// settings in it (pool_max_conns, pool_max_conn_idle_time, …) apply.
	URL string

	// MaxConns is a CEILING, not a request. When the URL sets pool_max_conns,
	// MaxConns can only lower it: a URL handed to the application by whoever
	// runs the database is that application's share of the server's
	// connections, and every process of it (the server, a console command)
	// must fit inside that share together. When the URL does not set it,
	// MaxConns sets the size. Zero leaves it to the URL or to pgx.
	MaxConns int32

	// MaxConnIdleTime overrides DefaultMaxConnIdleTime. A URL that sets
	// pool_max_conn_idle_time wins over both.
	MaxConnIdleTime time.Duration
}

// String keeps the URL out of logs: fmt's %v and %+v print this instead of
// the fields, and the URL carries the password.
func (c Config) String() string {
	return fmt.Sprintf("pg.Config{URL: [redacted], MaxConns: %d, MaxConnIdleTime: %s}", c.MaxConns, c.MaxConnIdleTime)
}

// GoString does the same for %#v.
func (c Config) GoString() string { return c.String() }

// LogValue does the same for log/slog.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(slog.String("url", "[redacted]"),
		slog.Int("max_conns", int(c.MaxConns)), slog.Duration("max_conn_idle_time", c.MaxConnIdleTime))
}

// ErrNoURL: Config.URL is empty.
var ErrNoURL = errors.New("pg: no database URL")

// ParseConfig turns a Config into a pgxpool configuration, for an
// application that needs to adjust something else before opening the pool.
//
// Errors never include the password. pgx redacts it in most shapes but not in
// all of them (a keyword/value string with spaces around the equals sign, a
// password in the query string), so this package scrubs every password it
// can find in the URL out of the message before returning it.
func ParseConfig(c Config) (*pgxpool.Config, error) {
	if strings.TrimSpace(c.URL) == "" {
		return nil, ErrNoURL
	}
	cfg, err := pgxpool.ParseConfig(c.URL)
	if err != nil {
		return nil, fmt.Errorf("pg: invalid database URL: %s", scrub(err.Error(), c.URL))
	}
	if c.MaxConns > 0 && (!sets(c.URL, "pool_max_conns") || cfg.MaxConns > c.MaxConns) {
		cfg.MaxConns = c.MaxConns
	}
	if !sets(c.URL, "pool_max_conn_idle_time") {
		cfg.MaxConnIdleTime = DefaultMaxConnIdleTime
		if c.MaxConnIdleTime > 0 {
			cfg.MaxConnIdleTime = c.MaxConnIdleTime
		}
	}
	return cfg, nil
}

// Open builds the pool and pings the server, so a wrong URL or an unreachable
// database fails at start-up instead of on the first request.
func Open(ctx context.Context, c Config) (*pgxpool.Pool, error) {
	cfg, err := ParseConfig(c)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pg: opening the pool: %s", scrub(err.Error(), c.URL))
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pg: the database does not answer: %s", scrub(err.Error(), c.URL))
	}
	return pool, nil
}

// SQL is the same pool as a *sql.DB, for Bun (bun.NewDB(pg.SQL(pool), …)) or
// goose. It shares the pool's connections and its ceiling.
//
// Use it instead of sql.Open(url): pool_max_conns and the other pool_*
// settings belong to pgxpool, and sql.Open forwards them to the server as
// runtime parameters, which it rejects ("unrecognized configuration
// parameter") and closes the connection.
func SQL(pool *pgxpool.Pool) *sql.DB { return stdlib.OpenDBFromPool(pool) }

// sets reports whether the connection string sets key, in URL or in
// keyword/value form.
func sets(dsn, key string) bool {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		return err == nil && u.Query().Has(key)
	}
	// libpq allows spaces around the equals sign: "pool_max_conns = 10".
	dsn = spacedEquals.ReplaceAllString(dsn, "=")
	for _, field := range strings.Fields(dsn) {
		if k, _, ok := strings.Cut(field, "="); ok && strings.TrimSpace(k) == key {
			return true
		}
	}
	return false
}

var spacedEquals = regexp.MustCompile(`\s*=\s*`)

// Where a password can hide in a connection string.
var (
	kvPassword    = regexp.MustCompile(`(?i)\bpassword\s*=\s*('(?:[^'\\]|\\.)*'|\S+)`)
	queryPassword = regexp.MustCompile(`(?i)[?&]password=([^&#\s]*)`)
	userinfo      = regexp.MustCompile(`://[^/@:]*:([^@/]*)@`)
)

// scrub removes from msg every password found in dsn, raw and decoded.
func scrub(msg, dsn string) string {
	var secrets []string
	add := func(v string) {
		v = strings.Trim(v, "'")
		if v == "" {
			return
		}
		secrets = append(secrets, v)
		if d, err := url.QueryUnescape(v); err == nil && d != v {
			secrets = append(secrets, d)
		}
		if e := url.QueryEscape(v); e != v {
			secrets = append(secrets, e)
		}
	}
	for _, re := range []*regexp.Regexp{kvPassword, queryPassword, userinfo} {
		for _, m := range re.FindAllStringSubmatch(dsn, -1) {
			add(m[1])
		}
	}
	if u, err := url.Parse(dsn); err == nil && u.User != nil {
		if p, ok := u.User.Password(); ok {
			add(p)
		}
	}
	for _, s := range secrets {
		msg = strings.ReplaceAll(msg, s, "xxxxx")
	}
	return msg
}
