package pg_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sociodo/socio-libs/pg"
)

func TestMaxConnsIsACeiling(t *testing.T) {
	cases := []struct {
		name string
		url  string
		max  int32
		want int32
	}{
		// The URL is the application's share: the ceiling lowers it...
		{"URL above the ceiling", "postgres://u:p@h/db?sslmode=require&pool_max_conns=10", 8, 8},
		// ...but never raises it.
		{"URL below the ceiling", "postgres://u:p@h/db?pool_max_conns=3", 8, 3},
		{"no ceiling", "postgres://u:p@h/db?pool_max_conns=10", 0, 10},
		// Without pool_max_conns in the URL, MaxConns sets the size.
		{"URL silent", "postgres://u:p@h/db", 12, 12},
		{"keyword/value", "host=h user=u dbname=db pool_max_conns=10", 4, 4},
		{"keyword/value with spaces", "host=h user=u pool_max_conns = 3", 8, 3},
	}
	for _, c := range cases {
		cfg, err := pg.ParseConfig(pg.Config{URL: c.url, MaxConns: c.max})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if cfg.MaxConns != c.want {
			t.Errorf("%s: %d connections, want %d", c.name, cfg.MaxConns, c.want)
		}
	}
}

func TestIdleConnectionsCloseBeforeTheServerCutsThem(t *testing.T) {
	cfg, err := pg.ParseConfig(pg.Config{URL: "postgres://u:p@h/db"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConnIdleTime != pg.DefaultMaxConnIdleTime {
		t.Errorf("idle time %v, want %v", cfg.MaxConnIdleTime, pg.DefaultMaxConnIdleTime)
	}
	cfg, _ = pg.ParseConfig(pg.Config{URL: "postgres://u:p@h/db", MaxConnIdleTime: time.Minute})
	if cfg.MaxConnIdleTime != time.Minute {
		t.Errorf("override: %v", cfg.MaxConnIdleTime)
	}
	cfg, _ = pg.ParseConfig(pg.Config{URL: "postgres://u:p@h/db?pool_max_conn_idle_time=2m", MaxConnIdleTime: time.Minute})
	if cfg.MaxConnIdleTime != 2*time.Minute {
		t.Errorf("the URL should win: %v", cfg.MaxConnIdleTime)
	}
}

// A connection string carries a password. No error this package returns may
// repeat it: errors end up in logs, and logs travel.
func TestErrorsNeverCarryThePassword(t *testing.T) {
	const secret = "s3cr3t-Pa55w0rd"
	if _, err := pg.ParseConfig(pg.Config{}); !errors.Is(err, pg.ErrNoURL) {
		t.Errorf("empty URL: %v", err)
	}
	for _, bad := range []string{
		"postgres://user:" + secret + "@host:notaport/db",
		"postgres://user:" + secret + "@host/db?pool_max_conns=many",
		"host=h password=" + secret + " pool_max_conns=many",
		// The two shapes pgx itself does not redact.
		"host=h password = " + secret + " pool_max_conns=many",
		"postgres://user@host/db?password=" + secret + "&pool_max_conns=many",
		"host=h password='" + secret + "' pool_max_conns=many",
		"postgres://user:" + secret + "@host/db?pool_max_conn_idle_time=never",
	} {
		_, err := pg.ParseConfig(pg.Config{URL: bad})
		if err == nil {
			t.Errorf("%q parsed", bad)
			continue
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error repeats the password: %v", err)
		}
	}

	// An unquoted keyword/value password with spaces is several words to the
	// parser, and pgx from v5.11 quotes one of them in its error. The
	// password may even hold what looks like a keyword=value pair.
	for _, pw := range []string{"Fr0nt-half Back-half", "Fr0nt-half x=1 Back-half"} {
		_, err := pg.ParseConfig(pg.Config{URL: "host=h password = " + pw + " pool_max_conns=10"})
		if err == nil {
			continue // pgx before v5.11 takes the extra words as parameters
		}
		if msg := err.Error(); strings.Contains(msg, "Fr0nt-half") || strings.Contains(msg, "Back-half") {
			t.Errorf("password %q: the error repeats part of it: %v", pw, err)
		}
	}

	// And a URL that parses but whose server is not there.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := pg.Open(ctx, pg.Config{URL: "postgres://user:" + secret + "@127.0.0.1:1/db?connect_timeout=2"})
	if err == nil {
		t.Fatal("opened a pool to a closed port")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("the error repeats the password: %v", err)
	}
}

// Printing or logging a Config must not print the URL.
func TestConfigNeverPrintsTheURL(t *testing.T) {
	const secret = "s3cr3t-Pa55w0rd"
	c := pg.Config{URL: "postgres://user:" + secret + "@host/db", MaxConns: 4}
	var logged strings.Builder
	slog.New(slog.NewTextHandler(&logged, nil)).Info("opening", "db", c)
	for _, out := range []string{fmt.Sprint(c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c), logged.String()} {
		if strings.Contains(out, secret) || strings.Contains(out, "host/db") {
			t.Errorf("the URL leaked: %s", out)
		}
	}
}

// With a ceiling of 5, thirty concurrent queries never use more than five
// connections. Each one lasts long enough that, without a ceiling, each would
// have its own.
func TestThePoolNeverExceedsItsCeiling(t *testing.T) {
	pool := openPool(t, pg.Config{MaxConns: 5})
	ctx := testCtx(t)
	var (
		mu   sync.Mutex
		pids = map[int]bool{}
		wg   sync.WaitGroup
		errs = make(chan error, 30)
	)
	for range 30 {
		wg.Go(func() {
			var pid int
			if err := pool.QueryRow(ctx, "SELECT pg_backend_pid() FROM pg_sleep(0.2)").Scan(&pid); err != nil {
				errs <- err
				return
			}
			mu.Lock()
			pids[pid] = true
			mu.Unlock()
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if len(pids) > 5 || len(pids) < 2 {
		t.Fatalf("%d distinct connections; the ceiling is 5", len(pids))
	}
}
