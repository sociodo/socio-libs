# fail

Errors that never show the client what went wrong inside: a sentence for the
user when the error is for the user, and otherwise a fixed sentence with a
reference, while the detail goes only to the log.

```
go get github.com/sociodo/socio-libs/fail
```

## Two kinds of errors

An error is for the user only when the code says so:

```go
return fail.New(fail.State, "The invoice is already void.")
return fail.Wrap(err, fail.Invalid, "The CSV could not be read.") // err goes to the log
return fail.Newf(fail.Conflict, "There is already an instance called %q.", name)
```

Everything else — a PostgreSQL error, a timeout, a panic, an `*Error` of Kind
`Internal` — answers 500 with a fixed sentence:

```
Something went wrong on our side (reference 3f9a1c07). Try again; if it keeps happening, give this reference to support.
```

and the log has the cause under `ref=3f9a1c07`. In JSON, a 5xx always says the
same code, and the one the application gave the error stays in the log:

```json
{"error": "Something went wrong on our side (reference 3f9a1c07). …", "code": "internal", "request_id": "3f9a1c07"}
```

The zero `Kind` is `Internal`,
and so is a kind the package does not know: forgetting to classify an error
hides it, it does not show it.

`Newf` is strict with its arguments: an error among them shows only the
Message of a public `*Error`; anything else becomes "…", and the answer
carries a reference.

## The handler

```go
h, err := fail.NewHandler(fail.Config{
	Translate: catalog,          // func(error) *fail.Error: sql.ErrNoRows, SQLSTATEs, sentinels
	Page:      renderPage,       // a browser
	Toast:     renderToast,      // htmx (HX-Request: true)
	JSON:      renderJSON,       // Accept or Content-Type application/json
	RequestID: func(r *http.Request) string { return middleware.GetReqID(r.Context()) },
	NotFoundStatus: http.StatusUnprocessableEntity, // 0 means 404
	RetryAfter:     30 * time.Second,               // with fail.Unavailable
	Phrases: fail.Phrases{
		Internal: "Algo salió mal de nuestro lado (referencia %s). Intenta de nuevo.",
	},
})

router.Use(h.Recover) // a panic answers like an internal error

func (s *Server) invoice(w http.ResponseWriter, r *http.Request) {
	inv, err := s.store.Invoice(r.Context(), id)
	if err != nil {
		s.fail.Fail(w, r, err)
		return
	}
	…
}
```

- The renderers get a clean copy: `Code`, `Message` and `Hint` are what the
  client may read (`Code` is `internal` in every 5xx), `Status` is set, `Ref`
  too when something was withheld, and `Cause` is nil. They cannot leak what
  they do not have.
- The reference is the request's own id (`RequestID`) when it is 1 to 64
  letters, digits, `-` or `_`; otherwise it is a random one. chi's default ids
  (`host/abc-000042`) carry the host name, so they stay in the log, next to
  the random `ref`.
- The JSON shape is a contract with your clients, so you write it. The
  default is `{"error": "…"}`, plus `code` when the error has one and
  `request_id` when something was withheld. An API that answers JSON whatever the request
  says gets its own `Handler` with `Page` set to the JSON renderer.
- The default log goes to `slog.Default()`: errors for the user at info, the
  rest at error with `ref`, `request_id`, the real `code`, `method`, `path`
  (without the query string) and the cause. `Config.Log` replaces it; it gets the error with its
  cause, and `Ref` is set when the answer withheld something.
- `Error.Status` replaces the kind's status for a public kind (413 for a file
  too large). An internal error is always 500 and `Unavailable` 503.

| Kind | Status | Message shown | Retryable |
|---|---|---|---|
| `Internal` (zero) | 500 | no, fixed sentence + reference | yes |
| `Invalid` | 422 | yes | no |
| `NotFound` | 404 or `NotFoundStatus` | yes | no |
| `Unauthenticated` | 401 | yes | no |
| `Forbidden` | 403 | yes | no |
| `Conflict` | 409 | yes | yes |
| `State` | 409 | yes | no |
| `Limit` | 429 | yes | no |
| `Plan` | 402 | yes | no |
| `Unavailable` | 503 | no, fixed sentence + reference | yes |

## Keep a test in the application

The library cannot see your handlers. The applications it came from each have
a test that fails when a handler writes `err.Error()` into a response, and
one that breaks the database on purpose and checks the answer: no SQLSTATE,
no driver text, a reference, and that reference in the log.
