package fail

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// Render writes the answer for a failed request. The error it gets is
// already clean: Code, Message and Hint are what the client may read (in a
// 5xx, Code is [CodeInternal]), Status is set, Ref is set when something was
// withheld, and Cause is nil.
type Render func(w http.ResponseWriter, r *http.Request, e *Error)

// Config is what the application decides. The zero value works: no catalog,
// plain-text pages, {"error": "…"} JSON, English, and the log in
// slog.Default().
type Config struct {
	// Translate is the application's catalog: it turns an error that is not
	// an [*Error] (sql.ErrNoRows, a PostgreSQL unique violation, a store
	// sentinel) into one. It returns nil for what it does not recognize,
	// which then answers as [Internal]. When the returned error has no
	// Cause, the original error becomes its cause, for the log.
	Translate func(error) *Error

	// Page answers a browser; Toast, an htmx request (HX-Request: true);
	// JSON, a request that sends or accepts application/json. Toast falls
	// back to Page. Page defaults to plain text ("Message Hint"); JSON, to
	// {"error": "Message"}, with "code" when the error has one and
	// "request_id" when the answer withheld something.
	//
	// The JSON shape is a contract with the application's clients, so each
	// application writes its own. An API that should answer JSON whatever
	// the request says gets its own Handler with Page set to the JSON
	// renderer.
	Page, Toast, JSON Render

	// Log writes the record of a failure. It gets the error with its Cause
	// and Ref (set when the answer withheld something: log that at error
	// level). The default writes to slog.Default(): errors for the user at
	// info level, the rest at error level with the cause.
	//
	// A user who types a date wrong is not an incident. If that went into
	// the error log, the error log would stop showing the real incidents.
	Log func(r *http.Request, e *Error)

	// RequestID returns the request's id (with chi,
	// middleware.GetReqID(r.Context())). The default Log adds it to the
	// record as request_id, and it is the reference the client sees, so the
	// answer, this record and the access log share one id.
	//
	// It goes out only when it is 1 to 64 letters, digits, "-" or "_".
	// Otherwise the client gets a random reference, which the log has as
	// ref: chi's default ids ("host/abc-000042") carry the server's host
	// name. Without RequestID the reference is always random.
	RequestID func(r *http.Request) string

	// NotFoundStatus is the status of [NotFound]; 0 means 404. It must be a
	// 4xx (some applications answer 422).
	NotFoundStatus int

	// RetryAfter, when positive, is sent as Retry-After with [Unavailable].
	RetryAfter time.Duration

	Phrases Phrases
}

// Phrases are the sentences the Handler writes itself. Each has exactly one
// %s, where the reference goes. An empty one is English.
type Phrases struct {
	// Internal answers an internal error.
	Internal string // "Something went wrong on our side (reference %s). Try again; if it keeps happening, give this reference to support."
	// Unavailable answers [Unavailable].
	Unavailable string // "The service is not available right now (reference %s). Try again in a moment."
	// Withheld follows the Message of a [Newf] error that left something out.
	Withheld string // " (reference %s)"
}

func or(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

func (p Phrases) withDefaults() Phrases {
	return Phrases{
		Internal:    or(p.Internal, "Something went wrong on our side (reference %s). Try again; if it keeps happening, give this reference to support."),
		Unavailable: or(p.Unavailable, "The service is not available right now (reference %s). Try again in a moment."),
		Withheld:    or(p.Withheld, " (reference %s)"),
	}
}

// oneRef reports whether p has exactly one verb, and it is %s.
func oneRef(p string) bool {
	rest := strings.ReplaceAll(p, "%%", "")
	return strings.Count(rest, "%") == 1 && strings.Contains(rest, "%s")
}

// Handler answers failed requests. A nil *Handler answers with the zero
// Config.
type Handler struct {
	c Config
}

// NewHandler checks the configuration and builds a Handler.
func NewHandler(c Config) (*Handler, error) {
	c.Phrases = c.Phrases.withDefaults()
	for name, p := range map[string]string{
		"Internal": c.Phrases.Internal, "Unavailable": c.Phrases.Unavailable, "Withheld": c.Phrases.Withheld,
	} {
		if !oneRef(p) {
			return nil, fmt.Errorf("fail: Phrases.%s needs exactly one %%s, for the reference: %q", name, p)
		}
	}
	if c.NotFoundStatus == 0 {
		c.NotFoundStatus = http.StatusNotFound
	}
	if c.NotFoundStatus < 400 || c.NotFoundStatus > 499 {
		return nil, fmt.Errorf("fail: NotFoundStatus must be a 4xx, not %d", c.NotFoundStatus)
	}
	if c.RetryAfter < 0 {
		return nil, fmt.Errorf("fail: RetryAfter is negative (%s)", c.RetryAfter)
	}
	return &Handler{c: c}, nil
}

var zero = func() *Handler {
	h, err := NewHandler(Config{})
	if err != nil {
		panic(err) // the defaults are constants: this is a bug here
	}
	return h
}()

// Fail answers the request with err.
//
// An [*Error] of a public kind goes out with its Message and Hint. Anything
// else — an internal kind, an error the catalog does not recognize, a nil
// error — is a 500 (or 503 for [Unavailable]) with a fixed sentence, the code
// [CodeInternal] and a reference; the detail and the real code go only to the
// log.
func (h *Handler) Fail(w http.ResponseWriter, r *http.Request, err error) {
	if h == nil {
		h = zero
	}
	logged := h.classify(err)
	out := h.clean(r, logged)
	logged.Status, logged.Ref = out.Status, out.Ref

	h.log(r, logged)

	hdr := w.Header()
	hdr.Del("Content-Length") // whatever the handler meant to send, this is not it
	hdr.Set("X-Content-Type-Options", "nosniff")
	if logged.Kind == Unavailable && h.c.RetryAfter > 0 {
		secs := int64((h.c.RetryAfter + time.Second - 1) / time.Second)
		hdr.Set("Retry-After", strconv.FormatInt(secs, 10))
	}
	h.render(r)(w, r, out)
}

// classify turns err into the *Error to log: a copy, never the caller's.
func (h *Handler) classify(err error) *Error {
	if err == nil {
		// Reaching here without an error means a handler took the failure
		// branch without failing — usually a nil *Error typed into an
		// error, which is not a nil error. Answering nothing left a blank
		// 200 on screen, with no message, and that is how the bug stayed
		// hidden. It goes out as internal and the log says why.
		return &Error{Kind: Internal, Cause: errors.New("fail: Fail called with a nil error")}
	}
	if e, ok := errors.AsType[*Error](err); ok {
		if e == nil {
			return &Error{Kind: Internal, Cause: fmt.Errorf("fail: a nil *Error inside %T", err)}
		}
		c := *e
		if err != error(e) {
			c.Cause = err // the whole chain, with the context around e
		}
		return &c
	}
	if h.c.Translate != nil {
		if e := h.c.Translate(err); e != nil {
			c := *e
			if c.Cause == nil {
				c.Cause = err
			}
			return &c
		}
	}
	return &Error{Kind: Internal, Cause: err}
}

// clean is what the client may see of e.
func (h *Handler) clean(r *http.Request, e *Error) *Error {
	p := h.c.Phrases
	out := &Error{Kind: e.Kind, Code: e.Code}
	if !e.Kind.known() {
		out.Kind = Internal
	}
	switch {
	case out.Kind == Unavailable:
		out.Code, out.Status, out.Ref = CodeInternal, http.StatusServiceUnavailable, h.ref(r)
		out.Message = fmt.Sprintf(p.Unavailable, out.Ref)
	case !out.Kind.Public():
		out.Code, out.Status, out.Ref = CodeInternal, http.StatusInternalServerError, h.ref(r)
		out.Message = fmt.Sprintf(p.Internal, out.Ref)
	default:
		out.Status = out.Kind.Status()
		if out.Kind == NotFound {
			out.Status = h.c.NotFoundStatus
		}
		if e.Status >= 400 && e.Status <= 499 {
			out.Status = e.Status
		}
		out.Message, out.Hint = e.Message, e.Hint
		if out.Message == "" {
			out.Message = http.StatusText(out.Status)
		}
		if e.withheld {
			out.Ref = h.ref(r)
			out.Message += fmt.Sprintf(p.Withheld, out.Ref)
		}
	}
	return out
}

// ref is the reference for the client: the request's own id when it is safe
// to show, a random one otherwise.
func (h *Handler) ref(r *http.Request) string {
	if h.c.RequestID != nil {
		if id := h.c.RequestID(r); showable(id) {
			return id
		}
	}
	return newRef()
}

// showable reports whether a request id may go out in an answer: short, and
// with no character a host name, a path or markup would need.
func showable(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range []byte(id) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// newRef is a random reference, 8 hex digits: enough to find one line in the
// log of a day, short enough to read over the phone.
func newRef() string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read does not fail
	return hex.EncodeToString(b[:])
}

func (h *Handler) log(r *http.Request, e *Error) {
	if h.c.Log != nil {
		h.c.Log(r, e)
		return
	}
	level, msg := slog.LevelInfo, "request refused"
	if e.Ref != "" {
		level, msg = slog.LevelError, "request failed"
	}
	attrs := []slog.Attr{
		slog.String("kind", e.Kind.String()),
		slog.Int("status", e.Status),
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
	}
	if e.Ref != "" {
		attrs = append(attrs, slog.String("ref", e.Ref))
	}
	if h.c.RequestID != nil {
		if id := h.c.RequestID(r); id != "" {
			attrs = append(attrs, slog.String("request_id", id))
		}
	}
	if e.Code != "" {
		attrs = append(attrs, slog.String("code", e.Code))
	}
	if e.Message != "" {
		attrs = append(attrs, slog.String("message", e.Message))
	}
	if e.Cause != nil {
		attrs = append(attrs, slog.String("err", e.Cause.Error()))
	}
	slog.Default().LogAttrs(r.Context(), level, msg, attrs...)
}

// render chooses the renderer by what the request asks for.
func (h *Handler) render(r *http.Request) Render {
	switch {
	case wantsJSON(r):
		if h.c.JSON != nil {
			return h.c.JSON
		}
		return plainJSON
	case r.Header.Get("HX-Request") == "true" && h.c.Toast != nil:
		return h.c.Toast
	case h.c.Page != nil:
		return h.c.Page
	}
	return plainText
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json") ||
		strings.Contains(r.Header.Get("Content-Type"), "application/json")
}

func plainText(w http.ResponseWriter, _ *http.Request, e *Error) {
	text := e.Message
	if e.Hint != "" {
		text += " " + e.Hint
	}
	http.Error(w, text, e.Status)
}

func plainJSON(w http.ResponseWriter, _ *http.Request, e *Error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(struct {
		Error     string `json:"error"`
		Code      string `json:"code,omitempty"`
		RequestID string `json:"request_id,omitempty"`
	}{e.Message, e.Code, e.Ref})
}

// Recover answers a panic in next as an internal error, with the panic and
// its stack in the log. http.ErrAbortHandler is panicked again: it is how a
// handler asks net/http to drop the connection.
//
// If next had already started the answer, the error is written after it;
// there is no taking back what was sent.
func (h *Handler) Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(v)
			}
			h.Fail(w, r, &Error{Kind: Internal, Cause: fmt.Errorf("panic: %v\n%s", v, debug.Stack())})
		}()
		next.ServeHTTP(w, r)
	})
}
