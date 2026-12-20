// Package nitro is declarative list views over Bun: search, filters, sorting
// and pagination.
//
// What it buys you is not saving a couple of lines: it is the ALLOWLIST.
// `sort` and the filters arrive from the query string, and that is exactly
// where an injected ORDER BY, or a filter on a column the screen never shows,
// gets in. ParseParams drops everything that was not declared.
package nitro

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/uptrace/bun"
)

// Option is a value/label pair for selects and filters.
type Option struct {
	Value string
	Label string
}

// Filter declares a filterable field. Field is the query-param name; Col is the
// SQL column (defaults to Field — qualify it with an alias when there are
// JOINs). If Apply is nil, text equality is used (column = value); for
// non-text types (bool, dates, numbers, uuids) supply an Apply: comparing such
// a column with arbitrary text from the query string makes PostgreSQL reject
// the query (SQLSTATE 22P02), and the user gets an error page instead of an
// empty list.
type Filter struct {
	Field string
	Col   string
	Apply func(q *bun.SelectQuery, value string) *bun.SelectQuery
}

func (f Filter) col() string {
	if f.Col != "" {
		return f.Col
	}
	return f.Field
}

// ListConfig is the declarative configuration of a list view: which fields are
// searchable, which are filterable, which may be sorted, and how many rows a
// page holds.
type ListConfig struct {
	SearchFields []string          // columns to search (unaccent ILIKE)
	Filters      []Filter          // filterable fields (the allowlist)
	Sortable     map[string]string // public key -> SQL column
	DefaultSort  string            // e.g. "name" or "-created_at"
	PerPage      int
}

// ListParams are the parameters of the current request (the query string).
type ListParams struct {
	Q       string
	Sort    string // "-" prefix for descending
	Page    int
	Filters map[string]string
}

// MaxSearchLen caps the search text, in characters. A search box needs a few
// words; a megabyte of pattern is somebody measuring how slow ILIKE gets.
const MaxSearchLen = 200

// MaxPage caps the page number, so page × per-page can never overflow into a
// negative offset.
const MaxPage = 1_000_000

// ParseParams reads q, sort, page and the allowed filters from the query string.
func ParseParams(r *http.Request, cfg ListConfig) ListParams {
	qs := r.URL.Query()
	p := ListParams{
		Q:       truncate(strings.TrimSpace(qs.Get("q")), MaxSearchLen),
		Sort:    strings.TrimSpace(qs.Get("sort")),
		Page:    1,
		Filters: map[string]string{},
	}
	if n, err := strconv.Atoi(qs.Get("page")); err == nil && n > 0 {
		p.Page = min(n, MaxPage)
	}
	// Sort only if it is on the allowlist.
	if key := strings.TrimPrefix(p.Sort, "-"); key != "" {
		if _, ok := cfg.Sortable[key]; !ok {
			p.Sort = ""
		}
	}
	for _, f := range cfg.Filters {
		if v := strings.TrimSpace(qs.Get(f.Field)); v != "" {
			p.Filters[f.Field] = v
		}
	}
	return p
}

// Apply adds search, filters and sort to the query — the heart of the list view.
func Apply(q *bun.SelectQuery, cfg ListConfig, p ListParams) *bun.SelectQuery {
	// Search: an OR of unaccent ILIKE across the search fields. % and _ typed
	// by the user are literal characters, not wildcards.
	if p.Q != "" && len(cfg.SearchFields) > 0 {
		pattern := "%" + likeEscaper.Replace(p.Q) + "%"
		q = q.WhereGroup(" AND ", func(g *bun.SelectQuery) *bun.SelectQuery {
			for _, col := range cfg.SearchFields {
				g = g.WhereOr("unaccent(?) ILIKE unaccent(?)", bun.Ident(col), pattern)
			}
			return g
		})
	}

	// Allowed filters only.
	for _, f := range cfg.Filters {
		v, ok := p.Filters[f.Field]
		if !ok {
			continue
		}
		if f.Apply != nil {
			// In its own group: an OR inside a custom filter must not escape it
			// and widen the scope.
			q = q.WhereGroup(" AND ", func(g *bun.SelectQuery) *bun.SelectQuery { return f.Apply(g, v) })
		} else {
			q = q.Where("? = ?", bun.Ident(f.col()), v)
		}
	}

	// Sort: the requested one when valid, the default otherwise.
	sort := p.Sort
	if sort == "" {
		sort = cfg.DefaultSort
	}
	if sort != "" {
		desc := strings.HasPrefix(sort, "-")
		key := strings.TrimPrefix(sort, "-")
		if col, ok := cfg.Sortable[key]; ok {
			dir := "ASC"
			if desc {
				dir = "DESC"
			}
			q = q.OrderExpr("? ?", bun.Ident(col), bun.Safe(dir))
		}
	}
	return q
}

// BoolFilter is the usual Apply for boolean columns ("true"/"false").
func BoolFilter(col string) func(*bun.SelectQuery, string) *bun.SelectQuery {
	return func(q *bun.SelectQuery, v string) *bun.SelectQuery {
		return q.Where("? = ?", bun.Ident(col), v == "true")
	}
}

// Page is the paginated result.
type Page[T any] struct {
	Items      []T
	Total      int
	PageNum    int
	PerPage    int
	TotalPages int

	// Kept so pagination and sort URLs can be rebuilt without losing state.
	BasePath string
	Params   ListParams
}

// Run executes the whole list view: parsed params + base query → narrow by
// scope, apply the config, paginate, and return the page.
//
// The Scope is MANDATORY on purpose. It could have been an optional field of
// ListConfig, and then forgetting it would not be a compile error: the list
// would come back complete and nobody would notice until someone saw rows that
// are not theirs. Being in the signature, you either pass a rule or you pass
// All(), and that decision is written where it gets reviewed.
//
// It is applied BEFORE search and filters. The order does not change the result
// — it all ends up in the same WHERE clause — but it does change what you read
// while debugging: first what they may see, then what they asked for. The
// scope, the search and each custom filter go in their own parenthesised
// group, so an OR in one of them cannot widen the others.
//
// Two things stay the caller's responsibility:
//
//   - Build the base query q with AND conditions only. A top-level WhereOr in
//     q binds looser than the scope appended after it ("a OR b AND scope")
//     and lets rows through; wrap an OR in q.WhereGroup.
//   - basePath goes into every pagination and sort URL as-is. Pass a constant
//     path of your own ("/students"), never r.URL.Path.
//
// A page past the last one is served as the last page.
func Run[T any](ctx context.Context, q *bun.SelectQuery, cfg ListConfig, p ListParams, basePath string, sc Scope) (*Page[T], error) {
	per := cfg.PerPage
	if per <= 0 {
		per = 20
	}
	if p.Page < 1 {
		p.Page = 1
	}
	p.Page = min(p.Page, MaxPage)
	q = Apply(sc.Apply(q), cfg, p)

	var items []T
	total, err := q.Limit(per).Offset((p.Page-1)*per).ScanAndCount(ctx, &items)
	if err != nil {
		return nil, err
	}

	totalPages := (total + per - 1) / per
	if totalPages == 0 {
		totalPages = 1
	}
	if p.Page > totalPages {
		// Past the end (an old link, a list that shrank, a typed URL): serve
		// the last page instead of an empty one that says "Showing 401–420
		// of 336".
		p.Page = totalPages
		items = nil
		if total, err = q.Offset((p.Page-1)*per).ScanAndCount(ctx, &items); err != nil {
			return nil, err
		}
	}
	return &Page[T]{
		Items:      items,
		Total:      total,
		PageNum:    p.Page,
		PerPage:    per,
		TotalPages: totalPages,
		BasePath:   basePath,
		Params:     p,
	}, nil
}

// Info flattens the page into a struct with no generics — what the templ
// components (Pagination, SortTh) consume, since they cannot be generic.
func (p *Page[T]) Info() PageInfo {
	start := 0
	if p.Total > 0 {
		start = (p.PageNum-1)*p.PerPage + 1
	}
	end := min(p.PageNum*p.PerPage, p.Total)
	return PageInfo{
		Total:      p.Total,
		PageNum:    p.PageNum,
		TotalPages: p.TotalPages,
		Start:      start,
		End:        end,
		BasePath:   p.BasePath,
		Q:          p.Params.Q,
		Sort:       p.Params.Sort,
		Filters:    p.Params.Filters,
	}
}

// PageInfo carries page metadata plus the list state needed to build URLs.
type PageInfo struct {
	Total      int
	PageNum    int
	TotalPages int
	Start      int
	End        int
	BasePath   string
	Q          string
	Sort       string
	Filters    map[string]string
}

func (i PageInfo) HasPrev() bool  { return i.PageNum > 1 }
func (i PageInfo) HasNext() bool  { return i.PageNum < i.TotalPages }
func (i PageInfo) HasOther() bool { return i.TotalPages > 1 }

func (i PageInfo) values() url.Values {
	vals := url.Values{}
	if i.Q != "" {
		vals.Set("q", i.Q)
	}
	if i.Sort != "" {
		vals.Set("sort", i.Sort)
	}
	for k, v := range i.Filters {
		vals.Set(k, v)
	}
	return vals
}

func (i PageInfo) encode(vals url.Values) string {
	if len(vals) == 0 {
		return i.BasePath
	}
	return i.BasePath + "?" + vals.Encode()
}

// URL builds the URL of a page while preserving q, sort and filters.
func (i PageInfo) URL(page int) string {
	vals := i.values()
	if page > 1 {
		vals.Set("page", strconv.Itoa(page))
	}
	return i.encode(vals)
}

// SortURL toggles asc/desc for a column, resetting the page.
func (i PageInfo) SortURL(key string) string {
	vals := i.values()
	if i.Sort == key {
		vals.Set("sort", "-"+key)
	} else {
		vals.Set("sort", key)
	}
	return i.encode(vals)
}

// SortDir is "asc" | "desc" | "" for drawing the arrow in the header.
func (i PageInfo) SortDir(key string) string {
	switch i.Sort {
	case key:
		return "asc"
	case "-" + key:
		return "desc"
	}
	return ""
}

// Numbers returns the page numbers to render, with a window of +/-2;
// -1 stands for the ellipsis (…).
func (i PageInfo) Numbers() []int {
	var out []int
	for n := 1; n <= i.TotalPages; n++ {
		switch {
		case n == i.PageNum:
			out = append(out, n)
		case n > i.PageNum-3 && n < i.PageNum+3:
			out = append(out, n)
		case n == i.PageNum-3 || n == i.PageNum+3:
			out = append(out, -1)
		}
	}
	return out
}

// likeEscaper makes the user's text literal inside a LIKE pattern (PostgreSQL's
// default escape character is the backslash).
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
