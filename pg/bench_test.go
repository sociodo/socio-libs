package pg_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/sociodo/socio-libs/pg"
)

// SetTenant opens every tenant transaction: one round trip.
func BenchmarkSetTenant(b *testing.B) {
	u := os.Getenv("SOCIOLIBS_TEST_DATABASE_URL")
	if u == "" {
		b.Skip("SOCIOLIBS_TEST_DATABASE_URL is not set: this benchmark needs a real PostgreSQL")
	}
	ctx := context.Background()
	pool, err := pg.Open(ctx, pg.Config{URL: u, MaxConns: 2})
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Close()
	b.ReportAllocs()
	for b.Loop() {
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return pg.SetTenant(ctx, pg.PgxTx(tx), "0b9c6f4e-2f5a-4a8e-9a57-6f1f3c2d9e10")
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}
