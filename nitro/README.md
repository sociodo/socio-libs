# nitro

Declarative list views over [Bun](https://bun.uptrace.dev): search, filters,
sorting, pagination — and **row-level scope**.

```
go get github.com/sociodo/socio-libs/nitro
```

## The allowlist is the point

What this buys you is not saving a couple of lines. `sort` and the filters
arrive from the query string, and that is exactly where an injected `ORDER BY`,
or a filter on a column the screen never shows, gets in.

```go
cfg := nitro.ListConfig{
    SearchFields: []string{"stu.first_name", "stu.last_name"},
    Sortable:     map[string]string{"name": "stu.last_name", "grade": "g.ord"},
    Filters:      []nitro.Filter{{Field: "status", Col: "stu.status"}},
    PerPage:      20,
    DefaultSort:  "name",
}

p := nitro.ParseParams(r, cfg)   // ?sort=…&status=…&q=…&page=…
```

`ParseParams` drops everything that was not declared. `?sort=name;DROP TABLE
users` does not reach the query — not because it is escaped, but because `name`
is the only thing the config admits and anything else is discarded.

The same for filters: filtering on an undeclared column would let anyone probe a
value the screen never shows — a hash, a balance — by trial and error.

## Row-level scope

Permissions answer *"can they open the student list?"*. Scope answers **which
ones**. A teacher can open the list; they may only see their own.

```go
scope := nitro.Where("the teacher's courses",
    `EXISTS (SELECT 1 FROM section_subjects ss
             WHERE ss.section_id = e.section_id AND ss.teacher_id = ?)`, staffID)

page, err := nitro.Run[*Student](ctx, q, cfg, p, "/students", scope)
```

**`Run` requires a Scope.** It could have been an optional field of
`ListConfig`, and then forgetting it would not be a compile error: the list
would come back complete and nobody would notice until someone saw rows that are
not theirs. No test goes red, no error reaches the log.

Being in the signature, you either pass a rule or you pass `nitro.All()` — and
"here everyone sees everything" is then written down in the code, in plain sight
of whoever reviews it.

```go
nitro.All()                          // no restriction, declared on purpose
nitro.Nothing("no sections assigned") // denies every row, with a reason
nitro.Where(name, expr, args...)      // the ordinary case
nitro.Only(name, fn)                  // your own condition
```

**A scope nobody built denies.** The zero `Scope` — `var s Scope`, a
`Scope{Name: "mine"}`, the value a `switch` without a `default` returns — and
`Only(name, nil)` let **nothing** through. Showing everything is the failure no
test catches; showing nothing gets noticed the same day. "Everyone sees
everything" is spelled `nitro.All()`.

`Nothing` returns an impossible query rather than an error, so the caller does
not have to branch: a denied list and an empty list render the same way, and
`Denies()` lets you say *"you have none assigned"* instead of showing an empty
table with no explanation.

### The list and the detail use the same rule

```go
ok, err := scope.Allows(ctx, db.NewSelect().Model(&Student{}), "stu.id", id)
```

This is the piece that prevents the failure that actually happens: the list
filtering correctly and the detail not. Writing the condition twice — once for
the list, once for "may they open this?" — is how you end up with a record that
does not appear in the list but opens fine by typing the URL.

The scope is also applied **before** search and filters, and the scope, the
search and every custom filter each go in their own parentheses. An `OR`
inside one of them stays there: a filter written as `status = ? OR status IS
NULL` cannot open the NULL rows of every other user, and a scope written as
`owner = ? OR public` cannot make `Allows` say yes to any id.

Two things stay yours:

- **Build the base query with `AND` conditions only.** A top-level `WhereOr` in
  the query you pass binds looser than the scope appended after it
  (`a OR b AND scope`). Wrap an `OR` in `q.WhereGroup(" AND ", …)`.
- **`basePath` is written into every pagination and sort URL as-is.** Pass a
  constant path of your own (`"/students"`), never `r.URL.Path`.

Hostile input is bounded: the page number is capped (and a page past the last
one is served as the last), the search text is capped at 200 characters, and
`%` and `_` typed into the search box are characters, not wildcards. A filter on
a non-text column (number, date, uuid, bool) needs an `Apply` that parses the
value; with the default text comparison, a value that does not parse makes
PostgreSQL reject the query.

## Pagination that keeps its state

```go
info := page.Info()

info.URL(3)          // page 3, keeping q, sort and filters
info.SortURL("name") // toggles asc/desc and resets to page 1
info.SortDir("name") // "asc" | "desc" | "" for the header arrow
info.Numbers()       // the page numbers to draw, windowed
```

Page 1 carries no `?page=1`: the canonical URL of a list is the list.

Changing page keeps the search and the filters. It is the classic bug — you
search "ana", click page 2, and all 336 records are back — and it is covered by
a test.

## `nitro/ui` — the templ components

`SearchBar`, `FilterSelect`, `Pagination`, `SortTh`, `FormField`, `EmptyState`.

They talk to the server over [htmx](https://htmx.org) and repaint the list
without reloading the page and without writing JavaScript. They all carry the
`.nitro-filter-input` class and `hx-include`, which is what makes the search,
the filters and the sort **travel together**: without it, filtering wipes the
search the user has just typed.

The components write no words of their own except in `Pagination`, which
takes a `ui.Text`. The zero value is English; pass your own:

```go
var es = ui.Text{
    Label: "Paginación", Prev: "Anterior", Next: "Siguiente",
    Range: func(start, end, total int) string {
        return fmt.Sprintf("Mostrando %d–%d de %d", start, end, total)
    },
}

@ui.Pagination(info, "#list", es)
```

`nitro.css` ships the minimum styling. It is meant to be replaced.

Every value the components print is escaped by templ. The one exception is the
attribute **names** in `Field.Attrs`, written as-is: they must be constants in
your code (`"x-model"`, `"@change"`), never anything a user sent.

## What it does not do

It does not own your query. You build the base `*bun.SelectQuery` with your
joins and your columns; `nitro` adds the WHERE, the ORDER BY and the LIMIT, and
hands back the page. Nothing here knows about your schema.
