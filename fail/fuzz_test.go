package fail_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sociodo/socio-libs/fail"
)

// Whatever the request's headers say and whatever the error contains, an
// internal error never reaches the response and the response carries a
// reference.
func FuzzFail(f *testing.F) {
	for _, seed := range [][4]string{
		{"", "", "", "connection refused"},
		{"application/json", "", "", `pq: duplicate key "uq_users_email"`},
		{"text/html", "application/json; charset=utf-8", "true", "/srv/app/store.go:42"},
		{"*/*", "multipart/form-data", "false", "\x00\xff"},
		{"application/jsonx", "", "TRUE", "%s %w %!"},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3])
	}
	h, err := fail.NewHandler(fail.Config{Log: func(*http.Request, *fail.Error) {}})
	if err != nil {
		f.Fatal(err)
	}
	const mark = "SECRET-7f3a"
	f.Fuzz(func(t *testing.T, accept, contentType, hx, detail string) {
		for _, e := range []error{
			errors.New(mark + detail),
			&fail.Error{Kind: fail.Internal, Message: mark + detail, Hint: mark},
			fail.Newf(fail.Invalid, "save %s: %w", "x", errors.New(mark+detail)),
		} {
			r := httptest.NewRequest(http.MethodPost, "/x", nil)
			r.Header.Set("Accept", accept)
			r.Header.Set("Content-Type", contentType)
			r.Header.Set("HX-Request", hx)
			w := httptest.NewRecorder()
			h.Fail(w, r, e)
			body := w.Body.String()
			if strings.Contains(body, mark) {
				t.Fatalf("the cause reached the response: %q", body)
			}
			if !strings.Contains(body, "(reference ") {
				t.Fatalf("no reference: %q", body)
			}
			if w.Code != 500 && w.Code != 422 {
				t.Fatalf("status %d", w.Code)
			}
		}
	})
}
