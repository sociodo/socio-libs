package nitro

import (
	"context"
	stdsql "database/sql"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
)

// runDB is a Bun database with a temporary table of 45 students, 15 per
// guardian. It needs SOCIOLIBS_TEST_DATABASE_URL.
func runDB(t *testing.T) (context.Context, *bun.DB) {
	t.Helper()
	url := os.Getenv("SOCIOLIBS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SOCIOLIBS_TEST_DATABASE_URL is not set: this test needs a real PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	sqldb, err := stdsql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	// One connection: the temporary table lives in that session.
	sqldb.SetMaxOpenConns(1)
	db := bun.NewDB(sqldb, pgdialect.New())
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, `CREATE TEMP TABLE students AS
		SELECT g AS id, 'student ' || g AS name, (g % 3) + 1 AS guardian_id FROM generate_series(1, 45) g`); err != nil {
		t.Fatal(err)
	}
	return ctx, db
}

var _ = stdlib.GetDefaultDriver

type student struct {
	ID         int    `bun:"id"`
	Name       string `bun:"name"`
	GuardianID int    `bun:"guardian_id"`
}

func students(db *bun.DB) *bun.SelectQuery {
	return db.NewSelect().TableExpr("students AS stu").ColumnExpr("stu.*")
}

// A page past the last one (an old link, a list that shrank) is served as the
// last page, not as an empty page that says "Showing 401–420 of 15".
func TestAPagePastTheEndServesTheLastPage(t *testing.T) {
	ctx, db := runDB(t)
	c := ListConfig{Sortable: map[string]string{"id": "stu.id"}, DefaultSort: "id", PerPage: 10}
	r := httptest.NewRequest("GET", "/students?page=99", nil)
	page, err := Run[student](ctx, students(db), c, ParseParams(r, c), "/students",
		Where("the guardian's children", "stu.guardian_id = ?", 2))
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 15 || page.PageNum != 2 || page.TotalPages != 2 || len(page.Items) != 5 {
		t.Fatalf("total=%d page=%d of %d, %d items; want 15, page 2 of 2, 5 items",
			page.Total, page.PageNum, page.TotalPages, len(page.Items))
	}
	if info := page.Info(); info.Start != 11 || info.End != 15 {
		t.Errorf("shows %d–%d, want 11–15", info.Start, info.End)
	}
	for _, s := range page.Items {
		if s.GuardianID != 2 {
			t.Errorf("a row outside the scope: %+v", s)
		}
	}
}

// End to end: a scope nobody built returns no rows at all.
func TestRunWithAScopeNobodyBuiltReturnsNothing(t *testing.T) {
	ctx, db := runDB(t)
	c := ListConfig{PerPage: 10}
	page, err := Run[student](ctx, students(db), c, ListParams{Page: 1, Filters: map[string]string{}}, "/students", Scope{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("the zero Scope let %d rows through", page.Total)
	}
}
