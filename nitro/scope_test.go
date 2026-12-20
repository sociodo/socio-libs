package nitro

import (
	"strings"
	"testing"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
)

// The SQL is compared as text: you don't need a database to check that the
// scope's condition made it into the WHERE, and with no database these tests
// always run — which is what matters in something that decides who sees what.
var testDB = bun.NewDB(nil, pgdialect.New())

// bun renders the query with String(): nothing to connect to.
func sql(t *testing.T, q *bun.SelectQuery) string {
	t.Helper()
	return q.String()
}

func base() *bun.SelectQuery {
	return testDB.NewSelect().TableExpr("students stu").ColumnExpr("stu.id")
}

func TestAllDoesNotRestrict(t *testing.T) {
	if got := sql(t, All().Apply(base())); strings.Contains(got, "WHERE") {
		t.Errorf("All() added a WHERE: %s", got)
	}
}

// Nothing returns an impossible query, not an error: a denied list and an empty
// list render the same way, and the reason travels in the name.
func TestNothingLetsNothingThrough(t *testing.T) {
	s := Nothing("has no sections assigned")
	got := sql(t, s.Apply(base()))
	if !strings.Contains(got, "1 = 0") {
		t.Errorf("Nothing() did not block: %s", got)
	}
	if !s.Denies() {
		t.Error("Denies() should be true")
	}
	if s.Name != "has no sections assigned" {
		t.Errorf("the reason was lost: %q", s.Name)
	}
}

func TestWhereReachesTheQuery(t *testing.T) {
	s := Where("the guardian's children", "stu.guardian_id = ?", 42)
	got := sql(t, s.Apply(base()))
	if !strings.Contains(got, "stu.guardian_id = 42") {
		t.Errorf("the condition did not make it in: %s", got)
	}
}

// A Scope nobody built — `var s Scope`, `Scope{Name: "mine"}`, the value a
// switch without a default returns — must DENY. Showing everything is the
// failure no test catches; showing nothing gets noticed the same day.
func TestAScopeNobodyBuiltDeniesEverything(t *testing.T) {
	for name, s := range map[string]Scope{
		"zero value":  {},
		"only a name": {Name: "mine"},
		"Only(nil)":   Only("the teacher's courses", nil),
	} {
		if got := sql(t, s.Apply(base())); !strings.Contains(got, "1 = 0") {
			t.Errorf("%s let rows through: %s", name, got)
		}
		if !s.Denies() {
			t.Errorf("%s: Denies() should be true", name)
		}
	}
}

// An OR inside a scope stays inside it. Without the parentheses, Bun joins the
// conditions flat and "(owner = 7) OR (public) AND (id = 99)" opens any public
// row — and, in Allows, any id at all as soon as the user owns one row.
func TestAnOrInsideTheScopeCannotEscapeIt(t *testing.T) {
	s := Only("mine or public", func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where("stu.owner_id = ?", 7).WhereOr("stu.public")
	})
	got := sql(t, s.Apply(base()).Where("? = ?", bun.Ident("stu.id"), 99))
	want := `WHERE ((stu.owner_id = 7) OR (stu.public)) AND ("stu"."id" = 99)`
	if !strings.Contains(got, want) {
		t.Errorf("the scope's OR is not grouped:\n got %s\nwant %s", got, want)
	}
}

// THE test that justifies all of this: the list and the "may they open this
// row?" use THE SAME rule. Writing it twice is how you end up with a record
// that doesn't appear in the list but opens fine by typing the URL.
func TestListAndDetailUseTheSameRule(t *testing.T) {
	s := Where("the guardian's children", "stu.guardian_id = ?", 42)

	rows := sql(t, s.Apply(base()))
	detail := sql(t, s.Apply(base()).Where("? = ?", bun.Ident("stu.id"), 7))

	if !strings.Contains(rows, "stu.guardian_id = 42") {
		t.Fatalf("the list is not narrowed: %s", rows)
	}
	if !strings.Contains(detail, "stu.guardian_id = 42") {
		t.Fatalf("the detail does NOT carry the scope condition: %s", detail)
	}
	if !strings.Contains(detail, `"stu"."id" = 7`) {
		t.Errorf("the detail did not filter by id: %s", detail)
	}
}

// The scope is applied BEFORE the search: a user cannot widen what they see by
// typing something into the search box.
func TestSearchDoesNotWidenTheScope(t *testing.T) {
	s := Where("the guardian's children", "stu.guardian_id = ?", 42)
	cfg := ListConfig{SearchFields: []string{"stu.name"}, PerPage: 20}
	p := ListParams{Q: "ana", Filters: map[string]string{}}

	got := sql(t, Apply(s.Apply(base()), cfg, p))
	if !strings.Contains(got, "stu.guardian_id = 42") {
		t.Errorf("searching escaped the scope: %s", got)
	}
	if !strings.Contains(got, "ILIKE") {
		t.Errorf("the search was not applied: %s", got)
	}
}
