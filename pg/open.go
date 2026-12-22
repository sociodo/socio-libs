package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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

// looseWords returns the words of a keyword/value connection string that
// belong to no keyword=value pair. A well-formed string has none. They
// appear when an unquoted password holds a space ("password = abc def"): the
// parser reads it as several words, and pgx from v5.11 quotes the first one
// that is not a pair in its error ("missing \"=\" after …"). Looking for the
// next keyword is not enough, because the password itself may look like one
// ("abc x=1 def", found by FuzzErrorsNeverCarryThePassword). So every loose
// word goes: it is most likely a piece of a password, and a word that already
// broke the string tells the reader little.
func looseWords(dsn string) []string {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		return nil
	}
	var loose []string
	s := dsn
	for {
		s = strings.TrimLeft(s, kvSpace)
		if s == "" {
			return loose
		}
		end := strings.IndexAny(s, "="+kvSpace)
		if end < 0 {
			end = len(s)
		}
		key, rest := s[:end], strings.TrimLeft(s[end:], kvSpace)
		if !strings.HasPrefix(rest, "=") {
			loose = append(loose, key)
			s = rest
			continue
		}
		value, after := kvValue(strings.TrimLeft(rest[1:], kvSpace))
		if key == "" {
			loose = append(loose, value) // "= value" with no keyword
		}
		s = after
	}
}

// kvSpace is the whitespace of a keyword/value string, as libpq and pgx
// read it.
const kvSpace = " \t\n\r\v\f"

// kvValue splits s at the end of the keyword/value value it starts with:
// quoted ('…', with \' and \\) or up to the next space, where a backslash
// escapes the character after it.
func kvValue(s string) (value, rest string) {
	quoted := strings.HasPrefix(s, "'")
	i := 0
	if quoted {
		i = 1
	}
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case quoted && c == '\'':
			return s[:i+1], s[i+1:]
		case !quoted && strings.IndexByte(kvSpace, c) >= 0:
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// cuts are where a URL or keyword/value parser may split a password (pgx
// also splits hosts at commas, and host from port at a colon).
const cuts = "/?#@,:;=&'\"\\ \t\r\n"

// kvUnescaper undoes keyword/value quoting: \' and \\.
var kvUnescaper = strings.NewReplacer(`\'`, `'`, `\\`, `\`)

// scrub removes from msg every password found in dsn, raw and decoded.
//
// First it drops the copy of the connection string that pgx puts in its
// parse errors ("cannot parse `…`: why"): the reason is what helps, and a
// connection string that failed to parse is exactly the one whose password
// nobody can reliably find in it (an unquoted keyword/value password with a
// space in it is two words to the parser).
func scrub(msg, dsn string) string {
	const echo = "cannot parse `"
	if i := strings.Index(msg, echo); i >= 0 {
		if j := strings.LastIndex(msg, "`: "); j > i {
			msg = msg[:i] + "cannot parse the connection string" + msg[j+1:]
		} else {
			msg = msg[:i] + "cannot parse the connection string"
		}
	}
	var secrets []string
	// keep adds v as it is and as Go quotes it inside an error message
	// (invalid UTF-8 and control characters come out escaped: \xff).
	keep := func(v string) {
		secrets = append(secrets, v)
		if q := strconv.Quote(v); q[1:len(q)-1] != v {
			secrets = append(secrets, q[1:len(q)-1])
		}
	}
	add := func(v string) {
		v = strings.Trim(v, "'")
		if v == "" {
			return
		}
		forms := []string{v}
		if d, err := url.QueryUnescape(v); err == nil && d != v {
			forms = append(forms, d) // pgx decodes a percent-encoded password
		}
		if e := url.QueryEscape(v); e != v {
			forms = append(forms, e)
		}
		if u := kvUnescaper.Replace(v); u != v {
			forms = append(forms, u)
		}
		for _, f := range forms {
			keep(f)
			// A password is cut where a parser sees a delimiter: in a raw
			// URL, "user:pa#ss@host" parses as host "user", port "pa", and
			// the error quotes the port; pgx splits hosts at commas. Every
			// piece a parser could have cut out goes too, of every form
			// (found by FuzzErrorsNeverCarryThePassword). Pieces shorter
			// than three bytes are left: they would blank out ordinary words
			// of the message and give little away.
			for _, piece := range strings.FieldsFunc(f, func(r rune) bool { return strings.ContainsRune(cuts, r) || unicode.IsSpace(r) }) {
				if len(piece) >= 3 && piece != f {
					keep(piece)
				}
			}
		}
	}
	for _, re := range []*regexp.Regexp{kvPassword, queryPassword, userinfo} {
		for _, m := range re.FindAllStringSubmatch(dsn, -1) {
			add(m[1])
		}
	}
	for _, w := range looseWords(dsn) {
		// Same floor as for pieces: a one- or two-letter word would blank
		// out ordinary words of the message.
		if len(w) >= 3 {
			add(w)
		}
	}
	// Go's URL parser takes the userinfo up to the LAST "@"; a raw password
	// may hold an "@" of its own, which the regexp above stops at.
	if _, rest, ok := strings.Cut(dsn, "://"); ok {
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			if _, pw, ok := strings.Cut(rest[:at], ":"); ok {
				add(pw)
			}
		}
	}
	if u, err := url.Parse(dsn); err == nil && u.User != nil {
		if p, ok := u.User.Password(); ok {
			add(p)
		}
	}
	// Longest first, so a whole password is replaced before a piece of it
	// breaks it up.
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	for _, s := range secrets {
		msg = strings.ReplaceAll(msg, s, "xxxxx")
	}
	return msg
}
