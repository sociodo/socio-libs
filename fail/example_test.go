package fail_test

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"

	"github.com/sociodo/socio-libs/fail"
)

func ExampleHandler_Fail() {
	h, err := fail.NewHandler(fail.Config{
		// The application's catalog: what it knows how to say.
		Translate: func(err error) *fail.Error {
			if errors.Is(err, sql.ErrNoRows) {
				return fail.New(fail.NotFound, "That invoice does not exist.")
			}
			return nil
		},
		Log: func(*http.Request, *fail.Error) {}, // quiet, for the example
	})
	if err != nil {
		panic(err)
	}

	answer := func(err error) {
		w := httptest.NewRecorder()
		h.Fail(w, httptest.NewRequest(http.MethodGet, "/invoices/7", nil), err)
		// The reference is random; it is masked here so the output is stable.
		body := regexp.MustCompile(`[0-9a-f]{8}`).ReplaceAllString(w.Body.String(), "XXXXXXXX")
		fmt.Print(w.Code, " ", body)
	}

	answer(fail.New(fail.State, "The invoice is already void."))
	answer(fmt.Errorf("load invoice: %w", sql.ErrNoRows))
	answer(errors.New(`pq: relation "invoices" does not exist`))
	// Output:
	// 409 The invoice is already void.
	// 404 That invoice does not exist.
	// 500 Something went wrong on our side (reference XXXXXXXX). Try again; if it keeps happening, give this reference to support.
}
