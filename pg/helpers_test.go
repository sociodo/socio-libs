package pg_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sociodo/socio-libs/pg"
)

// testURL is the throwaway database the tests run against. It must allow
// creating schemas and roles: the row-level security tests create a role
// without BYPASSRLS and switch to it.
func testURL(t *testing.T) string {
	t.Helper()
	u := os.Getenv("SOCIOLIBS_TEST_DATABASE_URL")
	if u == "" {
		t.Skip("SOCIOLIBS_TEST_DATABASE_URL is not set: this test needs a real PostgreSQL")
	}
	return u
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func openPool(t *testing.T, c pg.Config) *pgxpool.Pool {
	t.Helper()
	if c.URL == "" {
		c.URL = testURL(t)
	}
	pool, err := pg.Open(testCtx(t), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// suffix makes names unique, so tests never collide with each other or with
// leftovers of an earlier run.
func suffix() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// tempSchema creates a schema that disappears with the test.
func tempSchema(t *testing.T, admin *pgxpool.Pool) string {
	t.Helper()
	name := "t_" + suffix()
	ctx := context.Background()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{name}.Sanitize()+" CASCADE")
	})
	return name
}
