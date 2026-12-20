package nitro

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/uptrace/bun"
)

// The allowlist is what separates this library from concatenating the query
// string into an ORDER BY. These tests are about security, not style.

func cfg() ListConfig {
	return ListConfig{
		SearchFields: []string{"name"},
		Sortable:     map[string]string{"name": "u.name", "created": "u.created_at"},
		Filters: []Filter{
			{Field: "status", Col: "u.status"},
			{Field: "active", Col: "u.is_active", Apply: BoolFilter("u.is_active")},
		},
		DefaultSort: "name",
		PerPage:     20,
	}
}

// params builds the request from UNESCAPED key=value pairs and escapes them
// here. httptest.NewRequest panics on an invalid URI, and the values worth
// testing — "name; DROP TABLE users" — are exactly that.
func params(pairs ...string) ListParams {
	vals := url.Values{}
	for _, pair := range pairs {
		k, v, _ := strings.Cut(pair, "=")
		vals.Set(k, v)
	}
	r := httptest.NewRequest("GET", "/x?"+vals.Encode(), nil)
	return ParseParams(r, cfg())
}

// A `sort` that is not in Sortable is DROPPED. If it got through it would end
// up inside an ORDER BY: the direct route to reading another table's columns,
// or worse.
func TestDisallowedSortIsDropped(t *testing.T) {
	casos := []string{
		"password",
		"-password",
		"u.name; DROP TABLE users",
		"(SELECT 1)",
		"name; --",
	}
	for _, c := range casos {
		if got := params("sort=" + c).Sort; got != "" {
			t.Errorf("sort=%q let %q through", c, got)
		}
	}
}

func TestAllowedSortSurvives(t *testing.T) {
	if got := params("sort=name").Sort; got != "name" {
		t.Errorf("sort = %q, want name", got)
	}
	// The descending minus is part of the value, not of the key.
	if got := params("sort=-created").Sort; got != "-created" {
		t.Errorf("sort = %q, want -created", got)
	}
}

// An undeclared filter is ignored entirely. Without this, anyone could filter
// on a column the screen never shows — a hash, a balance — and deduce its value
// by trial and error.
func TestOnlyDeclaredFiltersPass(t *testing.T) {
	p := params("status=active", "password=x", "is_admin=true")
	if p.Filters["status"] != "active" {
		t.Error("a declared filter was lost")
	}
	if _, hay := p.Filters["password"]; hay {
		t.Error("an UNDECLARED filter got through: password")
	}
	if len(p.Filters) != 1 {
		t.Errorf("hay %d filtros, esperaba 1: %v", len(p.Filters), p.Filters)
	}
}

// An empty filter is not a filter. If it were kept, the URL would keep dragging
// it along and the query would compare against an empty string.
func TestAnEmptyFilterDoesNotCount(t *testing.T) {
	if p := params("status=", "q=ana"); len(p.Filters) != 0 {
		t.Errorf("an empty filter got in: %v", p.Filters)
	}
}

func TestThePageIsNeverZeroOrNegative(t *testing.T) {
	for _, c := range []string{"page=0", "page=-3", "page=abc", "page="} {
		if got := params(c).Page; got != 1 {
			t.Errorf("%q gave page %d, want 1", c, got)
		}
	}
	if got := params("page=7").Page; got != 7 {
		t.Errorf("page = %d, want 7", got)
	}
}

// A custom filter with an OR inside stays in its own group: it must not widen
// the scope ("(guardian = 42) AND (status = 'active') OR (status IS NULL)"
// would show every NULL-status row of every guardian).
func TestAnOrInsideAFilterCannotEscapeTheScope(t *testing.T) {
	c := ListConfig{Filters: []Filter{{Field: "status", Apply: func(q *bun.SelectQuery, v string) *bun.SelectQuery {
		return q.Where("stu.status = ?", v).WhereOr("stu.status IS NULL")
	}}}}
	p := ListParams{Filters: map[string]string{"status": "active"}}
	s := Where("the guardian's children", "stu.guardian_id = ?", 42)
	got := sql(t, Apply(s.Apply(base()), c, p))
	want := `WHERE ((stu.guardian_id = 42)) AND ((stu.status = 'active') OR (stu.status IS NULL))`
	if !strings.Contains(got, want) {
		t.Errorf("the filter's OR is not grouped:\n got %s\nwant %s", got, want)
	}
}

// % and _ typed in the search box are characters, not wildcards: "100%" looks
// for "100%", and "_" does not match every row.
func TestTheSearchTreatsWildcardsAsText(t *testing.T) {
	c := ListConfig{SearchFields: []string{"stu.name"}}
	got := sql(t, Apply(base(), c, ListParams{Q: `100%_\`, Filters: map[string]string{}}))
	if !strings.Contains(got, `'%100\%\_\\%'`) {
		t.Errorf("the wildcards were not escaped: %s", got)
	}
}

func TestHostileInputIsBounded(t *testing.T) {
	if got := params("page=9223372036854775807").Page; got != MaxPage {
		t.Errorf("page = %d, want it capped at %d", got, MaxPage)
	}
	long := strings.Repeat("ñ", MaxSearchLen+50)
	if got := params("q=" + long).Q; len([]rune(got)) != MaxSearchLen {
		t.Errorf("the search kept %d characters, want %d", len([]rune(got)), MaxSearchLen)
	}
}

func TestTheSearchIsTrimmed(t *testing.T) {
	if got := params("q=  ana  ").Q; got != "ana" {
		t.Errorf("q = %q, want \"ana\"", got)
	}
}

// ---- Pagination ----

func pageOf(total, num, per int) PageInfo {
	p := &Page[int]{
		Total: total, PageNum: num, PerPage: per,
		TotalPages: (total + per - 1) / per,
		BasePath:   "/students",
		Params:     ListParams{Q: "ana", Sort: "-name", Filters: map[string]string{"status": "active"}},
	}
	if p.TotalPages == 0 {
		p.TotalPages = 1
	}
	return p.Info()
}

// "Showing 21-40 of 336". The range arithmetic is the one that is always wrong
// on the last page.
func TestTheShownRangeAddsUp(t *testing.T) {
	casos := []struct {
		total, num, per     int
		inicio, fin, total_ int
	}{
		{336, 1, 20, 1, 20, 17},
		{336, 2, 20, 21, 40, 17},
		{336, 17, 20, 321, 336, 17}, // last one: does NOT reach 340
		{0, 1, 20, 0, 0, 1},         // empty: must not say "1-0 of 0"
		{5, 1, 20, 1, 5, 1},
	}
	for _, c := range casos {
		i := pageOf(c.total, c.num, c.per)
		if i.Start != c.inicio || i.End != c.fin {
			t.Errorf("total=%d page=%d: range %d-%d, want %d-%d",
				c.total, c.num, i.Start, i.End, c.inicio, c.fin)
		}
		if i.TotalPages != c.total_ {
			t.Errorf("total=%d: %d pages, want %d", c.total, i.TotalPages, c.total_)
		}
	}
}

// Changing page must NOT lose the search or the filters. It is the classic
// bug: you search "ana", go to page 2, and all 336 are back.
func TestPagingKeepsSearchAndFilters(t *testing.T) {
	u, err := url.Parse(pageOf(336, 1, 20).URL(3))
	if err != nil {
		t.Fatal(err)
	}
	got := u.Query()
	for k, want := range map[string]string{"q": "ana", "sort": "-name", "status": "active", "page": "3"} {
		if got.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, got.Get(k), want)
		}
	}
	if u.Path != "/students" {
		t.Errorf("path = %q", u.Path)
	}
}

// Page 1 carries no ?page=1: the canonical URL of a list is the list.
func TestTheFirstPageCarriesNoNumber(t *testing.T) {
	if u := pageOf(336, 2, 20).URL(1); u == "" {
		t.Fatal("empty URL")
	} else if q, _ := url.Parse(u); q.Query().Has("page") {
		t.Errorf("page 1 carries page: %s", u)
	}
}

// Clicking the same column toggles asc/desc; clicking another starts at asc.
func TestSortToggles(t *testing.T) {
	i := pageOf(100, 1, 20) // Sort = "-name"
	u, _ := url.Parse(i.SortURL("name"))
	if got := u.Query().Get("sort"); got != "name" {
		t.Errorf("from -name, clicking name gives %q, want name", got)
	}
	u, _ = url.Parse(i.SortURL("created"))
	if got := u.Query().Get("sort"); got != "created" {
		t.Errorf("another column gives %q, want created", got)
	}
}

// Sorting returns to page 1. Otherwise you sort and stay on page 7 of a
// list that is no longer the same.
func TestSortingResetsThePage(t *testing.T) {
	p := &Page[int]{
		Total: 336, PageNum: 7, PerPage: 20, TotalPages: 17,
		BasePath: "/x", Params: ListParams{Filters: map[string]string{}},
	}
	u, _ := url.Parse(p.Info().SortURL("name"))
	if u.Query().Has("page") {
		t.Errorf("sorting kept the page: %s", u)
	}
}

func TestSortDir(t *testing.T) {
	i := pageOf(10, 1, 20) // Sort = "-name"
	if got := i.SortDir("name"); got != "desc" {
		t.Errorf("SortDir(name) = %q, want desc", got)
	}
	if got := i.SortDir("created"); got != "" {
		t.Errorf("SortDir of an unsorted column = %q, want empty", got)
	}
}

func TestHasPrevNext(t *testing.T) {
	first := pageOf(336, 1, 20)
	if first.HasPrev() || !first.HasNext() {
		t.Error("the first page has no previous and does have next")
	}
	last := pageOf(336, 17, 20)
	if !last.HasPrev() || last.HasNext() {
		t.Error("the last one has previous and no next")
	}
	only := pageOf(5, 1, 20)
	if only.HasOther() {
		t.Error("with a single page the paginator is not drawn")
	}
}
