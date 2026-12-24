// Package fail answers a request that failed without ever showing the client
// what went wrong inside.
//
// There are two kinds of errors, and the difference decides what the client
// sees:
//
//   - An error for the user ("the fee was already paid", "that name is
//     taken") is an [*Error] with a public [Kind]. Its Message and Hint are
//     written for the person reading them, and they go out as they are.
//   - Everything else — a PostgreSQL error, a timeout, a full disk, a panic,
//     an [*Error] of Kind [Internal] — goes out as a fixed sentence with a
//     reference ("Something went wrong on our side (reference 3f9a1c07)").
//     Its code is always [CodeInternal], whatever the application called it.
//     The detail and the real code go only to the log, under that same
//     reference, so support can find them when the user reads the reference
//     out.
//
// An error is for the user only when the code says so. Nothing is shown
// because it looks harmless: an error that nobody marked is internal, the
// zero [Kind] is [Internal], and a Kind this package does not know is treated
// as Internal too. The texts of PostgreSQL, the container engine, the network
// and the disk carry table and constraint names, paths and hosts: useless to
// the person reading them and one hint too many for someone who should not
// have it. In the applications this was extracted from, the last error of a
// background job went out whole, with paths on the disk, in the header of
// every page and in a status endpoint; three forms said "Could not save: "
// followed by the database's error.
//
// [Handler.Fail] is the one way an error reaches the client. It asks the
// application's catalog ([Config.Translate]) about errors it does not
// recognize, chooses the status, writes the log record and hands a cleaned
// copy of the error to the renderer that fits the request: a page, an htmx
// toast or JSON. The renderers never see the cause, so they cannot leak it.
// [Handler.Recover] does the same for a panic.
//
// The words a user reads, and the shape of the JSON (a contract with the
// application's clients), belong to the application: see [Config] and
// [Phrases]. The defaults are plain English and {"error": "…"}, plus the code
// and the request_id when the answer has them.
package fail

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// Kind classifies an error. It decides the status, whether the Message may
// reach the client, and whether retrying the same thing can work.
type Kind int

const (
	// Internal is our fault, and the zero value: an error nobody classified
	// is internal. The client gets a fixed sentence and a reference.
	Internal Kind = iota
	// Invalid: what the user sent is wrong. 422.
	Invalid
	// NotFound: it does not exist, or it belongs to another tenant. 404, or
	// [Config.NotFoundStatus].
	//
	// It also covers "exists, but is not yours": a 403 there would confirm
	// that it exists, which already leaks information between tenants.
	NotFound
	// Unauthenticated: no session, or it expired. 401.
	Unauthenticated
	// Forbidden: there is a session, but the role does not allow it. 403.
	Forbidden
	// Conflict: someone else changed it first. 409; retrying after a reload
	// can work.
	Conflict
	// State: the data is fine, the moment is not (the period is closed, the
	// invoice is already void). 409; retrying the same thing will not work.
	State
	// Limit: it goes over a cap. 429.
	Limit
	// Plan: the plan the customer pays for does not include it. 402.
	Plan
	// Unavailable: we could not check, so we cannot answer yet (the database
	// does not respond). 503, with Retry-After when [Config.RetryAfter] is
	// set. Like Internal, the client gets a fixed sentence and a reference.
	//
	// It exists because the alternative was worse: an API that answered 401
	// when the database was down while checking a key made the integration
	// on the other side treat a good key as revoked.
	Unavailable
)

var kindNames = [...]string{
	Internal:        "internal",
	Invalid:         "invalid",
	NotFound:        "not_found",
	Unauthenticated: "unauthenticated",
	Forbidden:       "forbidden",
	Conflict:        "conflict",
	State:           "state",
	Limit:           "limit",
	Plan:            "plan",
	Unavailable:     "unavailable",
}

func (k Kind) known() bool { return k >= Internal && int(k) < len(kindNames) }

// String is the kind's name in snake case ("not_found"), stable for logs and
// JSON. A kind this package does not know is "internal".
func (k Kind) String() string {
	if !k.known() {
		return kindNames[Internal]
	}
	return kindNames[k]
}

// Public reports whether an error of this kind is for the user, so its
// Message and Hint may reach the client. Internal, Unavailable and any kind
// this package does not know are not.
func (k Kind) Public() bool {
	return k.known() && k != Internal && k != Unavailable
}

// Retryable reports whether trying the same thing again can work. A
// concurrency conflict can (reload and save again); a refused permission
// cannot, and offering "try again" there only frustrates.
func (k Kind) Retryable() bool {
	return k == Conflict || !k.Public()
}

// Status is the kind's default HTTP status. [Handler] uses it unless the
// error or the configuration says otherwise.
func (k Kind) Status() int {
	switch k {
	case Invalid:
		return http.StatusUnprocessableEntity
	case NotFound:
		return http.StatusNotFound
	case Unauthenticated:
		return http.StatusUnauthorized
	case Forbidden:
		return http.StatusForbidden
	case Conflict, State:
		return http.StatusConflict
	case Limit:
		return http.StatusTooManyRequests
	case Plan:
		return http.StatusPaymentRequired
	case Unavailable:
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

// CodeInternal is the Code of every answer that is our fault (a 5xx). The
// code the application gave the error is in the log.
const CodeInternal = "internal"

// Error is an error with its kind and, when it is for the user, the words to
// show. The application builds it with [New], [Wrap], [Newf] or a literal,
// and its catalog returns it from [Config.Translate].
//
// What the client sees is decided by [Handler.Fail], not by the fields
// alone: Code, Message and Hint go out only when Kind is public; Cause never
// does.
type Error struct {
	Kind Kind
	// Code is a stable, searchable code chosen by the application
	// ("FEE-ALREADY-PAID"): one the user can read over the phone and the
	// team can grep for. It goes out only when Kind is public; every other
	// answer (a 5xx) says [CodeInternal], and the real code goes to the log:
	// "SYS-DB-POOL" tells an outsider which part of us is broken.
	Code string
	// Message and Hint are for the user: what happened, with the data of the
	// case, and what to do now. They go out only when Kind is public.
	Message, Hint string
	// Cause is the error underneath, for the log. It never reaches the
	// client.
	Cause error
	// Status replaces the kind's status for a public kind (a file that is
	// too large is Invalid, but the answer is 413). Only 4xx values count;
	// an internal error is always 500 and an unavailable one 503.
	Status int
	// Ref is the reference of an answer that withheld something: the
	// request_id of the JSON, and the reference in the sentence. The
	// [Handler] sets it; the application leaves it empty.
	Ref string

	withheld bool // Message stands in for an error the user may not see
}

// New is an error for the user, with nothing underneath.
func New(kind Kind, message string) *Error {
	return &Error{Kind: kind, Message: message}
}

// Wrap is an error for the user with its cause attached. The user sees
// message; cause goes to the log.
func Wrap(cause error, kind Kind, message string) *Error {
	return &Error{Kind: kind, Message: message, Cause: cause}
}

// Newf formats a message for the user, like [fmt.Errorf] (%w included: the
// error arguments are the Cause, and errors.Is and errors.As find them).
//
// The other arguments reach the user as they are formatted, so they must be
// data of the case, never secrets. An argument that is an error shows only
// what the user may see: the Message of an [*Error] of a public kind, and
// "…" for anything else. In that last case the answer also carries a
// reference, and the error goes to the log at error level.
func Newf(kind Kind, format string, args ...any) *Error {
	shown := make([]any, len(args))
	var causes []error
	withheld := false
	for i, a := range args {
		err, ok := a.(error)
		if !ok {
			shown[i] = a
			continue
		}
		causes = append(causes, err)
		if u, ok := errors.AsType[*Error](err); ok && u != nil && u.Kind.Public() {
			shown[i] = u.Message
			withheld = withheld || u.withheld
		} else {
			shown[i] = "…"
			withheld = true
		}
	}
	message := fmt.Sprintf(strings.ReplaceAll(format, "%w", "%v"), shown...)
	return &Error{
		Kind:     kind,
		Message:  strings.TrimSpace(message),
		Cause:    errors.Join(causes...),
		withheld: withheld,
	}
}

// Error is the text for the log: code, message and cause. It is not for the
// client.
func (e *Error) Error() string {
	if e == nil {
		return "fail: nil *Error"
	}
	var parts []string
	for _, s := range []string{e.Code, e.Message} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if e.Cause != nil {
		parts = append(parts, e.Cause.Error())
	}
	if len(parts) == 0 {
		return e.Kind.String() + " error"
	}
	return strings.Join(parts, ": ")
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}
