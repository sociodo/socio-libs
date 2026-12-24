package fail_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sociodo/socio-libs/fail"
)

// secret is what an internal error says: it must never reach a response.
const secret = `pq: duplicate key value violates unique constraint "uq_users_email" at /srv/app/store.go`

var refRe = regexp.MustCompile(`reference ([0-9a-f]{8})`)

// captureLog points slog.Default at a buffer for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func handler(t *testing.T, c fail.Config) *fail.Handler {
	t.Helper()
	h, err := fail.NewHandler(c)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func do(h *fail.Handler, r *http.Request, err error) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.Fail(w, r, err)
	return w
}

func get() *http.Request { return httptest.NewRequest(http.MethodGet, "/invoices/7", nil) }

// checkWithheld: the body has no trace of the cause, carries a reference, and
// the log has the cause under that reference.
func checkWithheld(t *testing.T, body string, log *bytes.Buffer) string {
	t.Helper()
	for _, leak := range []string{"uq_users_email", "/srv/app", "duplicate key", "pq:"} {
		if strings.Contains(body, leak) {
			t.Errorf("the response carries the internal error (%q): %q", leak, body)
		}
	}
	m := refRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("the response has no reference: %q", body)
	}
	if log != nil {
		line := log.String()
		if !strings.Contains(line, "level=ERROR") || !strings.Contains(line, "ref="+m[1]) || !strings.Contains(line, "uq_users_email") {
			t.Errorf("the log has no detail for reference %s:\n%s", m[1], line)
		}
	}
	return m[1]
}

func TestUnrecognizedIsA500WithAReference(t *testing.T) {
	log := captureLog(t)
	w := do(handler(t, fail.Config{}), get(), errors.New(secret))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", w.Code)
	}
	checkWithheld(t, w.Body.String(), log)
	if !strings.HasPrefix(w.Body.String(), "Something went wrong on our side (reference ") {
		t.Errorf("body %q", w.Body.String())
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("no nosniff")
	}
}

// Two failures, two references: the reference is not derived from the error.
func TestReferencesAreRandom(t *testing.T) {
	captureLog(t)
	h := handler(t, fail.Config{})
	a := refRe.FindStringSubmatch(do(h, get(), errors.New(secret)).Body.String())
	b := refRe.FindStringSubmatch(do(h, get(), errors.New(secret)).Body.String())
	if a == nil || b == nil || a[1] == b[1] {
		t.Fatalf("references %v and %v", a, b)
	}
}

func TestUserErrorGoesOutAsItIs(t *testing.T) {
	log := captureLog(t)
	h := handler(t, fail.Config{})
	for _, c := range []struct {
		err    error
		status int
	}{
		{fail.New(fail.Invalid, "The date is after the end of the period."), 422},
		{fail.New(fail.NotFound, "The date is after the end of the period."), 404},
		{fail.New(fail.Unauthenticated, "The date is after the end of the period."), 401},
		{fail.New(fail.Forbidden, "The date is after the end of the period."), 403},
		{fail.New(fail.Conflict, "The date is after the end of the period."), 409},
		{fail.New(fail.State, "The date is after the end of the period."), 409},
		{fail.New(fail.Limit, "The date is after the end of the period."), 429},
		{fail.New(fail.Plan, "The date is after the end of the period."), 402},
		// The cause stays in the log; no reference, because nothing the user
		// needs was withheld.
		{fail.Wrap(errors.New(secret), fail.Invalid, "The date is after the end of the period."), 422},
		// Wrapped again by the code on the way up.
		{fmt.Errorf("save period: %w", fail.New(fail.Invalid, "The date is after the end of the period.")), 422},
	} {
		w := do(h, get(), c.err)
		if w.Code != c.status || w.Body.String() != "The date is after the end of the period.\n" {
			t.Errorf("%v: %d %q", c.err, w.Code, w.Body.String())
		}
	}
	if strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("errors for the user went to the error log:\n%s", log)
	}
	if !strings.Contains(log.String(), "uq_users_email") || !strings.Contains(log.String(), "save period") {
		t.Errorf("the log lost the cause or the context around the error:\n%s", log)
	}
}

func TestHint(t *testing.T) {
	captureLog(t)
	e := fail.New(fail.State, "The period closed on March 15.")
	e.Hint = "Ask an administrator to reopen it."
	w := do(handler(t, fail.Config{}), get(), e)
	if w.Body.String() != "The period closed on March 15. Ask an administrator to reopen it.\n" {
		t.Errorf("%q", w.Body.String())
	}
}

func TestEmptyMessageOfAPublicKind(t *testing.T) {
	captureLog(t)
	w := do(handler(t, fail.Config{}), get(), &fail.Error{Kind: fail.NotFound})
	if w.Code != 404 || w.Body.String() != "Not Found\n" {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
}

// An internal *Error loses its Message and Hint on the way out, whoever wrote
// them: a catalog entry that put a SQLSTATE in its text does not leak it.
func TestInternalKindIsAlwaysTheFixedSentence(t *testing.T) {
	log := captureLog(t)
	h := handler(t, fail.Config{})
	for _, e := range []*fail.Error{
		{Kind: fail.Internal, Code: "SYS-DB", Message: "The database refused: " + secret, Hint: secret},
		{Kind: fail.Kind(99), Message: secret},
		{Kind: fail.Kind(-1), Message: secret},
		{Message: secret, Status: http.StatusTeapot},
	} {
		log.Reset()
		w := do(h, get(), e)
		if w.Code != 500 {
			t.Errorf("%v: status %d", e, w.Code)
		}
		checkWithheld(t, w.Body.String(), log)
	}
}

// In a 5xx the client gets the code "internal" and a request_id; the code the
// application gave the error is in the log, under that same id, and nowhere
// in the answer, whichever renderer writes it.
func TestServerErrorsCarryTheInternalCode(t *testing.T) {
	log := captureLog(t)
	asJSON := get()
	asJSON.Header.Set("Accept", "application/json")
	for _, e := range []*fail.Error{
		{Kind: fail.Internal, Code: "SYS-DB-POOL", Message: secret},
		{Kind: fail.Unavailable, Code: "SYS-DB-POOL", Message: secret},
		{Kind: fail.Kind(99), Code: "SYS-DB-POOL", Message: secret},
	} {
		log.Reset()
		w := do(handler(t, fail.Config{}), asJSON, fmt.Errorf("load: %w", e))
		ref := checkWithheld(t, w.Body.String(), log)
		var body map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code < 500 ||
			body["code"] != fail.CodeInternal || body["request_id"] != ref || len(body) != 3 {
			t.Errorf("%v: %d %q", e.Kind, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "SYS-DB-POOL") {
			t.Errorf("%v: the real code reached the client: %q", e.Kind, w.Body.String())
		}
		if !strings.Contains(log.String(), "code=SYS-DB-POOL") {
			t.Errorf("%v: the log lacks the real code:\n%s", e.Kind, log)
		}

		var seen, logged *fail.Error
		h := handler(t, fail.Config{
			Page: func(_ http.ResponseWriter, _ *http.Request, e *fail.Error) { seen = e },
			Log:  func(_ *http.Request, e *fail.Error) { logged = e },
		})
		do(h, get(), e)
		if seen.Code != fail.CodeInternal || seen.Hint != "" || seen.Cause != nil || seen.Ref == "" {
			t.Errorf("%v: the renderer got %+v", e.Kind, seen)
		}
		if logged.Code != "SYS-DB-POOL" || logged.Ref != seen.Ref {
			t.Errorf("%v: Log got %+v", e.Kind, logged)
		}
	}

	// An error for the user keeps its own code, and has no request_id.
	w := do(handler(t, fail.Config{}), asJSON, &fail.Error{Kind: fail.State, Code: "INV-VOID", Message: "Already void."})
	if got, want := strings.TrimSpace(w.Body.String()), `{"error":"Already void.","code":"INV-VOID"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// The request's own id is the reference when it is safe to show; one that
// could carry a host name, a path or markup stays in the log.
func TestRequestIDAsReference(t *testing.T) {
	log := captureLog(t)
	r := get()
	r.Header.Set("Accept", "application/json")
	for id, shown := range map[string]bool{
		"0197f3c2-7a10-7bd2-9c1e-5f2d8e4b6a01": true,
		"req_8Fk2":                             true,
		strings.Repeat("a", 64):                true,
		strings.Repeat("a", 65):                false,
		"host/abc-000042":                      false,
		"web-1.internal":                       false,
		"<b>x</b>":                             false,
		"a b":                                  false,
		"é":                                    false,
		"":                                     false,
	} {
		log.Reset()
		w := do(handler(t, fail.Config{RequestID: func(*http.Request) string { return id }}), r, errors.New(secret))
		var body map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		got := body["request_id"]
		if (got == id) != shown || got == "" {
			t.Errorf("id %q: request_id %q", id, got)
		}
		if !shown && !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(got) {
			t.Errorf("id %q: %q is not a random reference", id, got)
		}
		if !strings.Contains(body["error"], "(reference "+got+")") || !strings.Contains(log.String(), "ref="+got) {
			t.Errorf("id %q: the sentence, the log and request_id %q disagree: %q\n%s", id, got, body["error"], log)
		}
	}
}

func TestNewfShowsOnlyWhatTheUserMaySee(t *testing.T) {
	log := captureLog(t)
	h := handler(t, fail.Config{})
	raw := errors.New(secret)
	taken := fail.New(fail.Conflict, "that name is taken")

	for _, c := range []struct {
		err      *fail.Error
		text     string
		withheld bool
	}{
		{fail.Newf(fail.Invalid, "there is already an instance called %q", "one"), `there is already an instance called "one"`, false},
		{fail.Newf(fail.Invalid, "%w (%s)", taken, "db:5432"), "that name is taken (db:5432)", false},
		{fail.Newf(fail.Invalid, "delete the data: %w", raw), "delete the data: … (reference ", true},
		{fail.Newf(fail.Invalid, "outside: %w", fail.Newf(fail.Invalid, "inside: %w", raw)), "outside: inside: … (reference ", true},
		{fail.Newf(fail.Invalid, "delete the data: %v", fmt.Errorf("ctx: %w", raw)), "delete the data: … (reference ", true},
		// An internal *Error is not shown either, whatever its Message says.
		{fail.Newf(fail.Invalid, "save: %w", &fail.Error{Message: secret}), "save: … (reference ", true},
	} {
		log.Reset()
		body := do(h, get(), c.err).Body.String()
		if !strings.HasPrefix(body, c.text) {
			t.Errorf("%v: %q, want %q", c.err, body, c.text)
		}
		if c.withheld {
			checkWithheld(t, body, log)
		} else if body != c.text+"\n" {
			t.Errorf("%v: %q, want exactly %q", c.err, body, c.text)
		}
	}

	err := fail.Newf(fail.Invalid, "delete the data: %w", raw)
	if !errors.Is(err, raw) || !strings.Contains(err.Error(), secret) {
		t.Errorf("the whole error was lost: %v", err)
	}
	if e := fail.Newf(fail.Invalid, "%w", taken); !errors.Is(e, taken) {
		t.Error("errors.Is does not find the user error inside")
	}
}

func TestTranslate(t *testing.T) {
	log := captureLog(t)
	errStore := errors.New("not found in store")
	h := handler(t, fail.Config{
		NotFoundStatus: http.StatusUnprocessableEntity,
		Translate: func(err error) *fail.Error {
			switch {
			case errors.Is(err, sql.ErrNoRows):
				return fail.New(fail.NotFound, "That invoice does not exist.")
			case errors.Is(err, errStore):
				return &fail.Error{Kind: fail.Internal, Message: "store says: " + err.Error()}
			}
			return nil
		},
	})

	w := do(h, get(), fmt.Errorf("load invoice 7: %w", sql.ErrNoRows))
	if w.Code != 422 || w.Body.String() != "That invoice does not exist.\n" {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
	if !strings.Contains(log.String(), "load invoice 7") {
		t.Errorf("the original error is not the cause in the log:\n%s", log)
	}

	log.Reset()
	w = do(h, get(), fmt.Errorf("%s: %w", secret, errStore))
	checkWithheld(t, w.Body.String(), log)

	log.Reset()
	w = do(h, get(), errors.New(secret)) // not in the catalog
	if w.Code != 500 {
		t.Errorf("status %d", w.Code)
	}
	checkWithheld(t, w.Body.String(), log)
}

func TestStatusOverride(t *testing.T) {
	captureLog(t)
	h := handler(t, fail.Config{})
	for _, c := range []struct {
		status, want int
	}{
		{http.StatusRequestEntityTooLarge, 413},
		{http.StatusOK, 422},                  // not a 4xx: the kind's
		{http.StatusInternalServerError, 422}, // not a 4xx: the kind's
		{0, 422},
	} {
		e := fail.New(fail.Invalid, "The file is too large.")
		e.Status = c.status
		if w := do(h, get(), e); w.Code != c.want {
			t.Errorf("Status %d: answered %d, want %d", c.status, w.Code, c.want)
		}
	}
}

func TestNilErrors(t *testing.T) {
	log := captureLog(t)
	h := handler(t, fail.Config{})

	w := do(h, get(), nil)
	if w.Code != 500 || refRe.FindString(w.Body.String()) == "" || !strings.Contains(log.String(), "nil error") {
		t.Errorf("nil: %d %q\n%s", w.Code, w.Body.String(), log)
	}

	// The trap: a nil *Error typed into an error is not a nil error.
	log.Reset()
	var e *fail.Error
	var err error = e
	w = do(h, get(), err)
	if w.Code != 500 || refRe.FindString(w.Body.String()) == "" || !strings.Contains(log.String(), "nil *Error") {
		t.Errorf("typed nil: %d %q\n%s", w.Code, w.Body.String(), log)
	}
	if e.Error() == "" || e.Unwrap() != nil {
		t.Error("a nil *Error panics or unwraps to something")
	}

	// A nil Handler is the zero Config.
	var nh *fail.Handler
	w = do(nh, get(), errors.New(secret))
	checkWithheld(t, w.Body.String(), nil)
}

func TestRenderers(t *testing.T) {
	captureLog(t)
	var got []string
	var seen []*fail.Error
	mark := func(name string) fail.Render {
		return func(w http.ResponseWriter, r *http.Request, e *fail.Error) {
			got = append(got, name)
			seen = append(seen, e)
			w.WriteHeader(e.Status)
		}
	}
	h := handler(t, fail.Config{Page: mark("page"), Toast: mark("toast"), JSON: mark("json")})
	for _, c := range []struct {
		header map[string]string
		want   string
	}{
		{nil, "page"},
		{map[string]string{"Accept": "text/html,application/xhtml+xml"}, "page"},
		{map[string]string{"HX-Request": "true"}, "toast"},
		{map[string]string{"Accept": "application/json"}, "json"},
		{map[string]string{"Content-Type": "application/json"}, "json"},
		{map[string]string{"HX-Request": "true", "Accept": "application/json"}, "json"},
	} {
		got = nil
		r := get()
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		do(h, r, errors.New(secret))
		do(h, r, fail.Wrap(errors.New(secret), fail.Invalid, "Wrong date."))
		if len(got) != 2 || got[0] != c.want || got[1] != c.want {
			t.Errorf("%v: %v, want %s", c.header, got, c.want)
		}
	}
	for _, e := range seen {
		if e.Cause != nil {
			t.Fatalf("a renderer saw the cause: %+v", e)
		}
	}

	// Toast falls back to Page.
	got = nil
	h = handler(t, fail.Config{Page: mark("page")})
	r := get()
	r.Header.Set("HX-Request", "true")
	do(h, r, errors.New(secret))
	if len(got) != 1 || got[0] != "page" {
		t.Errorf("toast without Toast: %v", got)
	}
}

func TestDefaultJSON(t *testing.T) {
	log := captureLog(t)
	r := get()
	r.Header.Set("Accept", "application/json")
	h := handler(t, fail.Config{})

	w := do(h, r, fail.New(fail.Conflict, "Someone saved first."))
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 409 || body["error"] != "Someone saved first." || len(body) != 1 {
		t.Errorf("%d %q", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}

	w = do(h, r, errors.New(secret))
	checkWithheld(t, w.Body.String(), log)
}

func TestStaleContentLengthIsDropped(t *testing.T) {
	captureLog(t)
	w := httptest.NewRecorder()
	w.Header().Set("Content-Length", "123456")
	handler(t, fail.Config{}).Fail(w, get(), errors.New(secret))
	if w.Header().Get("Content-Length") != "" {
		t.Error("the handler's Content-Length went out with the error")
	}
}

func TestUnavailable(t *testing.T) {
	log := captureLog(t)
	h := handler(t, fail.Config{RetryAfter: 1500 * time.Millisecond})
	w := do(h, get(), fail.Wrap(errors.New(secret), fail.Unavailable, "The database is down: "+secret))
	if w.Code != 503 || w.Header().Get("Retry-After") != "2" {
		t.Fatalf("%d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	checkWithheld(t, w.Body.String(), log)
	if !strings.HasPrefix(w.Body.String(), "The service is not available right now (reference ") {
		t.Errorf("%q", w.Body.String())
	}

	w = do(handler(t, fail.Config{}), get(), &fail.Error{Kind: fail.Unavailable})
	if w.Code != 503 || w.Header().Get("Retry-After") != "" {
		t.Errorf("without RetryAfter: %d %q", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestDefaultLog(t *testing.T) {
	log := captureLog(t)
	h := handler(t, fail.Config{RequestID: func(*http.Request) string { return "host/abc-000042" }})
	r := httptest.NewRequest(http.MethodPost, "/invoices/7/void?token=s3cr3t", nil)
	ref := checkWithheld(t, do(h, r, errors.New(secret)).Body.String(), log)
	line := log.String()
	for _, want := range []string{`msg="request failed"`, "ref=" + ref, "request_id=host/abc-000042", "method=POST", "path=/invoices/7/void", "status=500", "kind=internal"} {
		if !strings.Contains(line, want) {
			t.Errorf("the log lacks %s:\n%s", want, line)
		}
	}
	if strings.Contains(line, "s3cr3t") {
		t.Errorf("the query string went to the log:\n%s", line)
	}
	if strings.Contains(do(h, r, errors.New(secret)).Body.String(), "abc-000042") {
		t.Error("the request id reached the client")
	}

	log.Reset()
	e := fail.New(fail.Forbidden, "Only an admin can void an invoice.")
	e.Code = "ACC-ROLE"
	do(h, r, e)
	line = log.String()
	for _, want := range []string{"level=INFO", `msg="request refused"`, "code=ACC-ROLE", "kind=forbidden", "status=403"} {
		if !strings.Contains(line, want) {
			t.Errorf("the log lacks %s:\n%s", want, line)
		}
	}
	if strings.Contains(line, "ref=") {
		t.Errorf("a refusal got a reference:\n%s", line)
	}
}

func TestCustomLog(t *testing.T) {
	var logged *fail.Error
	var body string
	h := handler(t, fail.Config{Log: func(r *http.Request, e *fail.Error) { logged = e }})
	body = do(h, get(), errors.New(secret)).Body.String()
	if logged == nil || logged.Cause == nil || logged.Cause.Error() != secret || logged.Ref == "" ||
		!strings.Contains(body, logged.Ref) || logged.Status != 500 {
		t.Fatalf("%+v", logged)
	}
}

func TestRecover(t *testing.T) {
	log := captureLog(t)
	h := handler(t, fail.Config{})
	srv := h.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(secret)
	}))
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, get())
	if w.Code != 500 {
		t.Fatalf("status %d", w.Code)
	}
	checkWithheld(t, w.Body.String(), log)
	if !strings.Contains(log.String(), "panic: ") || !strings.Contains(log.String(), "fail_test.TestRecover") {
		t.Errorf("the log has no panic or stack:\n%s", log)
	}

	// Without a panic it is not there.
	ok := h.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	w = httptest.NewRecorder()
	ok.ServeHTTP(w, get())
	if w.Code != 204 {
		t.Errorf("status %d", w.Code)
	}

	// http.ErrAbortHandler goes on up.
	abort := h.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) }))
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Errorf("recovered %v, want http.ErrAbortHandler", v)
		}
	}()
	abort.ServeHTTP(httptest.NewRecorder(), get())
	t.Error("ErrAbortHandler was swallowed")
}

func TestNewHandlerChecks(t *testing.T) {
	for _, c := range []fail.Config{
		{Phrases: fail.Phrases{Internal: "Something broke."}},
		{Phrases: fail.Phrases{Internal: "Something broke (%s, %s)."}},
		{Phrases: fail.Phrases{Unavailable: "Down (%d)."}},
		{Phrases: fail.Phrases{Withheld: " (ref %s, 100%)"}},
		{NotFoundStatus: 200},
		{NotFoundStatus: 500},
		{RetryAfter: -time.Second},
	} {
		if _, err := fail.NewHandler(c); err == nil {
			t.Errorf("%+v: accepted", c)
		}
	}
	if _, err := fail.NewHandler(fail.Config{Phrases: fail.Phrases{Internal: "Algo falló (referencia %s), al 100%%."}}); err != nil {
		t.Error(err)
	}
}

func TestPhrases(t *testing.T) {
	captureLog(t)
	h := handler(t, fail.Config{Phrases: fail.Phrases{
		Internal: "Algo se rompió por dentro (referencia %s).",
		Withheld: " (referencia %s: el detalle está en el log)",
	}})
	if b := do(h, get(), errors.New(secret)).Body.String(); !regexp.MustCompile(`^Algo se rompió por dentro \(referencia [0-9a-f]{8}\)\.\n$`).MatchString(b) {
		t.Errorf("%q", b)
	}
	b := do(h, get(), fail.Newf(fail.Invalid, "no se pudo medir: %w", errors.New(secret))).Body.String()
	if !regexp.MustCompile(`^no se pudo medir: … \(referencia [0-9a-f]{8}: el detalle está en el log\)\n$`).MatchString(b) {
		t.Errorf("%q", b)
	}
}

func TestKind(t *testing.T) {
	for _, c := range []struct {
		k         fail.Kind
		name      string
		status    int
		public    bool
		retryable bool
	}{
		{fail.Internal, "internal", 500, false, true},
		{fail.Invalid, "invalid", 422, true, false},
		{fail.NotFound, "not_found", 404, true, false},
		{fail.Unauthenticated, "unauthenticated", 401, true, false},
		{fail.Forbidden, "forbidden", 403, true, false},
		{fail.Conflict, "conflict", 409, true, true},
		{fail.State, "state", 409, true, false},
		{fail.Limit, "limit", 429, true, false},
		{fail.Plan, "plan", 402, true, false},
		{fail.Unavailable, "unavailable", 503, false, true},
		{fail.Kind(42), "internal", 500, false, true},
	} {
		if c.k.String() != c.name || c.k.Status() != c.status || c.k.Public() != c.public || c.k.Retryable() != c.retryable {
			t.Errorf("%d: %s %d %v %v", int(c.k), c.k, c.k.Status(), c.k.Public(), c.k.Retryable())
		}
	}
	var zero fail.Kind
	if zero != fail.Internal {
		t.Error("the zero Kind is not Internal")
	}
}

func TestErrorText(t *testing.T) {
	cause := context.DeadlineExceeded
	for _, c := range []struct {
		e    *fail.Error
		want string
	}{
		{&fail.Error{Code: "INV-VOID", Message: "already void", Cause: cause}, "INV-VOID: already void: context deadline exceeded"},
		{fail.New(fail.Invalid, "wrong date"), "wrong date"},
		{&fail.Error{Cause: cause}, "context deadline exceeded"},
		{&fail.Error{Kind: fail.NotFound}, "not_found error"},
	} {
		if got := c.e.Error(); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	if !errors.Is(fail.Wrap(cause, fail.Invalid, "x"), context.DeadlineExceeded) {
		t.Error("Wrap loses the cause")
	}
}
