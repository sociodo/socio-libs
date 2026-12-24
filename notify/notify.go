// Package notify tells people what needs attention: a bell with the open
// notices inside the application, and a message to the person's phone (Web
// Push, and whatever [Channel] comes later) even when it is closed.
//
// It knows nothing about the application. The application says what is true
// now ("this ran out", "3 people to call") and who may see it; the package
// keeps track of what is new, what each person has seen and whom to tell.
//
// # Notices
//
// A notice opens when its condition starts being true and closes on its own
// when it stops. [Sync] takes the list of what is true now in a scope (a
// business, an organization): it opens what is new, updates the text of what
// is still open and closes what is gone. If the condition comes back, it is a
// new notice. The Key says which condition it is: "stock_out:<id>",
// "contact:2026-12-18". There are never two open notices with the same key.
//
// Audience is who may see it: a permission, a role, whatever the application
// uses. "" is everyone. Whoever asks passes the audiences they have.
//
// # Messages to a phone
//
// [Notifier] sends a [Message] to people through every configured [Channel].
// It does not need a notice: an announcement can be sent as it is. A channel
// is given user IDs and finds out by itself how to reach them, so adding email
// or WhatsApp is adding a channel to the [Config], and whoever calls
// [Notifier.Send] does not change.
//
// A message carries its own [Urgency] (whether to wake a phone that is saving
// battery) and Expires (when it stops being worth delivering: nothing is sent
// after it). The Web Push channel delivers to many devices at once, up to
// [WebPushConfig] Parallel, and tries again what may pass (a push service busy
// or down, the network) with waits that grow, as [Retry] says. [Result] says
// who was reached and who failed: those are the ones to try again later.
//
// # Tables
//
// The application puts these in its own migrations. The names are fixed; the
// foreign keys to its users and scopes are its own. "User" is whoever gets the
// messages: they can be customers in a portal, not only accounts.
//
//	CREATE TABLE notice (
//	    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
//	    scope_id uuid NOT NULL, key text NOT NULL, audience text NOT NULL DEFAULT '',
//	    level text NOT NULL DEFAULT 'info' CHECK (level IN ('info', 'warn', 'bad')),
//	    title text NOT NULL, body text NOT NULL DEFAULT '', url text NOT NULL DEFAULT '',
//	    opened_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
//	    resolved_at timestamptz, pushed_at timestamptz);
//	CREATE UNIQUE INDEX notice_open ON notice (scope_id, key) WHERE resolved_at IS NULL;
//	CREATE INDEX notice_scope ON notice (scope_id, opened_at DESC);
//	CREATE TABLE notice_read (user_id uuid NOT NULL, scope_id uuid NOT NULL,
//	    seen_at timestamptz NOT NULL, PRIMARY KEY (user_id, scope_id));
//	CREATE TABLE push_subscription (
//	    id uuid PRIMARY KEY DEFAULT gen_random_uuid(), user_id uuid NOT NULL,
//	    endpoint text NOT NULL UNIQUE, p256dh text NOT NULL, auth text NOT NULL,
//	    user_agent text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
//	    last_ok_at timestamptz);
//	CREATE INDEX push_subscription_user ON push_subscription (user_id);
//
// An application that only sends messages needs only push_subscription.
//
// With row-level security, scope_id is the tenant of notice and notice_read:
// call [Sync], [ClaimUnpushed] and the reads inside pg.WithTenant. A device is
// a person's, not a tenant's, so push_subscription has no policy, and
// [Notifier.Send] takes the pool: it talks to other servers, and must not hold
// a transaction open meanwhile.
//
// # What the application serves
//
// [JS] and [CSS] (the bell), [SW] at /sw.js (the service worker has to be at
// the root to get the messages of the whole application), and the routes
// [BellConfig] asks for.
package notify

import (
	"context"
	"errors"
	"time"

	"github.com/sociodo/socio-libs/pg"
)

// DB is what this package needs from the database: pg.Pgx(poolOrTx),
// pg.SQLDB(db) or pg.SQLTx(tx).
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pg.Result, error)
	Query(ctx context.Context, sql string, args ...any) (pg.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pg.Row
}

// Levels: how urgent it is.
const (
	Info = "info"
	Warn = "warn" // running out, about to expire
	Bad  = "bad"  // ran out, expired, overdue
)

// ErrNotFound means there is no such notice, or it is in another scope.
var ErrNotFound = errors.New("notify: not found")

// Notice is one thing that needs attention.
type Notice struct {
	ID       string
	Key      string
	Audience string
	Level    string
	Title    string
	Body     string
	// URL is where tapping it goes.
	URL        string
	OpenedAt   time.Time
	ResolvedAt *time.Time
	// Unseen: whoever asks has not seen it (it opened after they last opened
	// the bell).
	Unseen bool
}

// Open says whether it is still open.
func (n Notice) Open() bool { return n.ResolvedAt == nil }

// Sync makes the open notices of scopeID equal to current: it opens those that
// were not there (and returns them), updates the text of those that still are
// and closes those that are gone. If current has two with the same key, the
// first one counts. Call it in a transaction.
func Sync(ctx context.Context, db DB, scopeID string, current []Notice) (opened []Notice, err error) {
	open, err := openKeys(ctx, db, scopeID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, n := range current {
		if n.Key == "" || seen[n.Key] {
			continue
		}
		seen[n.Key] = true
		if n.Level == "" {
			n.Level = Info
		}
		if id, ok := open[n.Key]; ok {
			// Only if it changed: updated_at says when it really did.
			if _, err := db.Exec(ctx, `UPDATE notice SET level = $2, title = $3, body = $4, url = $5, audience = $6,
				updated_at = now() WHERE id = $1 AND (level, title, body, url, audience) IS DISTINCT FROM ($2, $3, $4, $5, $6)`,
				id, n.Level, n.Title, n.Body, n.URL, n.Audience); err != nil {
				return nil, err
			}
			continue
		}
		// Another process may have opened it at the same time (two versions of
		// the application during a deploy): the unique index prevents the
		// second one, and nothing happens here.
		err := db.QueryRow(ctx, `INSERT INTO notice (scope_id, key, audience, level, title, body, url)
			VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (scope_id, key) WHERE resolved_at IS NULL DO NOTHING
			RETURNING id, opened_at`, scopeID, n.Key, n.Audience, n.Level, n.Title, n.Body, n.URL).Scan(&n.ID, &n.OpenedAt)
		if errors.Is(err, pg.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		opened = append(opened, n)
	}
	var gone []string
	for key, id := range open {
		if !seen[key] {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		if _, err := db.Exec(ctx, `UPDATE notice SET resolved_at = now() WHERE id = ANY($1) AND resolved_at IS NULL`,
			gone); err != nil {
			return nil, err
		}
	}
	return opened, nil
}

func openKeys(ctx context.Context, db DB, scopeID string) (map[string]string, error) {
	rows, err := db.Query(ctx, `SELECT id, key FROM notice WHERE scope_id = $1 AND resolved_at IS NULL`, scopeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	open := map[string]string{}
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		open[key] = id
	}
	return open, rows.Err()
}

const noticeSelect = `SELECT n.id, n.key, n.audience, n.level, n.title, n.body, n.url, n.opened_at, n.resolved_at,
	n.resolved_at IS NULL AND n.opened_at > coalesce((SELECT r.seen_at FROM notice_read r
		WHERE r.user_id::text = $2 AND r.scope_id = n.scope_id), '-infinity')
	FROM notice n `

func query(ctx context.Context, db DB, sql string, args ...any) ([]Notice, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Notice
	for rows.Next() {
		var n Notice
		if err := rows.Scan(&n.ID, &n.Key, &n.Audience, &n.Level, &n.Title, &n.Body, &n.URL,
			&n.OpenedAt, &n.ResolvedAt, &n.Unseen); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// audiences are those of whoever asks, plus everyone's.
func audiences(a []string) []string { return append([]string{""}, a...) }

// OpenFor returns the open notices of scopeID that userID may see (with their
// audiences), the most urgent and newest first. limit 0 is all of them.
func OpenFor(ctx context.Context, db DB, scopeID, userID string, aud []string, limit int) ([]Notice, error) {
	var lim any
	if limit > 0 {
		lim = limit
	}
	return query(ctx, db, noticeSelect+`WHERE n.scope_id = $1 AND n.resolved_at IS NULL AND n.audience = ANY($3)
		ORDER BY CASE n.level WHEN 'bad' THEN 0 WHEN 'warn' THEN 1 ELSE 2 END, n.opened_at DESC LIMIT $4`,
		scopeID, userID, audiences(aud), lim)
}

// ClosedFor returns the notices that closed since then (what got solved), the
// most recent first.
func ClosedFor(ctx context.Context, db DB, scopeID, userID string, aud []string, since time.Time, limit int) ([]Notice, error) {
	return query(ctx, db, noticeSelect+`WHERE n.scope_id = $1 AND n.resolved_at >= $4 AND n.audience = ANY($3)
		ORDER BY n.resolved_at DESC LIMIT $5`, scopeID, userID, audiences(aud), since, limit)
}

// Get reads one notice of scopeID. It does not check the audience: the caller
// compares Audience with what the person may see before showing it.
func Get(ctx context.Context, db DB, scopeID, userID, id string) (*Notice, error) {
	ns, err := query(ctx, db, noticeSelect+`WHERE n.scope_id = $1 AND n.id::text = $3`, scopeID, userID, id)
	if err != nil {
		return nil, err
	}
	if len(ns) == 0 {
		return nil, ErrNotFound
	}
	return &ns[0], nil
}

// ScopeOf says which scope a notice belongs to (to open one of another
// business from the phone). The caller checks that the person belongs to it.
func ScopeOf(ctx context.Context, db DB, id string) (string, error) {
	var scope string
	err := db.QueryRow(ctx, `SELECT scope_id FROM notice WHERE id::text = $1`, id).Scan(&scope)
	if errors.Is(err, pg.ErrNoRows) {
		return "", ErrNotFound
	}
	return scope, err
}

// Unseen counts the open notices userID may see and has not seen.
func Unseen(ctx context.Context, db DB, scopeID, userID string, aud []string) (int, error) {
	var n int
	err := db.QueryRow(ctx, `SELECT count(*) FROM notice n WHERE n.scope_id = $1 AND n.resolved_at IS NULL
		AND n.audience = ANY($3) AND n.opened_at > coalesce((SELECT r.seen_at FROM notice_read r
			WHERE r.user_id::text = $2 AND r.scope_id = $1), '-infinity')`, scopeID, userID, audiences(aud)).Scan(&n)
	return n, err
}

// MarkSeen records that userID saw everything there was in scopeID until now.
func MarkSeen(ctx context.Context, db DB, scopeID, userID string) error {
	_, err := db.Exec(ctx, `INSERT INTO notice_read (user_id, scope_id, seen_at) VALUES ($1, $2, now())
		ON CONFLICT (user_id, scope_id) DO UPDATE SET seen_at = now()`, userID, scopeID)
	return err
}

// ClaimUnpushed marks the open notices of scopeID that had not been sent to a
// phone as sent, and returns them. What one process claims no other does: two
// of them do not send the same notice twice.
func ClaimUnpushed(ctx context.Context, db DB, scopeID string) ([]Notice, error) {
	return query(ctx, db, `UPDATE notice SET pushed_at = now()
		WHERE scope_id = $1 AND resolved_at IS NULL AND pushed_at IS NULL
		RETURNING id, key, audience, level, title, body, url, opened_at, resolved_at, false`, scopeID)
}
