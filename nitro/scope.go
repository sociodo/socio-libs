package nitro

import (
	"context"

	"github.com/uptrace/bun"
)

// Row-level scope: which rows THIS user may see, not which screens they may
// open.
//
// Those are two different questions and they get confused all the time.
// Permissions answer "can they open the student list?". Scope answers "WHICH
// ones?". A teacher can open the list; they may only see their own.
//
// The problem with doing it by hand is not writing the WHERE: it's remembering.
// Every new handler has to remember to call the function that narrows, and if
// it forgets, nothing fails — it simply shows too much. No test goes red, no
// error reaches the log, and nobody finds out until one parent sees another
// child's record.
//
// That is why Run REQUIRES a Scope. You cannot call it without deciding: either
// you pass a rule, or you pass All() and that decision is written down in the
// code, in plain sight of whoever reviews it.

// Scope narrows a query to the rows its subject may see.
type Scope struct {
	// Name describes the scope for logs and messages: "the teacher's courses",
	// "the guardian's children". It surfaces when something is denied, so write
	// it thinking about who will read it.
	Name string

	apply  func(*bun.SelectQuery) *bun.SelectQuery
	denies bool
}

// All — no restriction. You write it on purpose: passing All() declares "here
// everyone sees everything", and that is reviewable. Omitting it would not be.
func All() Scope {
	return Scope{Name: "everything", apply: func(q *bun.SelectQuery) *bun.SelectQuery { return q }}
}

// Nothing denies every row.
//
// It returns an impossible query rather than an error so the caller doesn't have
// to branch: an empty list and a denied list render the same way, and the reason
// travels in Name.
func Nothing(reason string) Scope {
	return Scope{
		Name:   reason,
		denies: true,
		apply: func(q *bun.SelectQuery) *bun.SelectQuery {
			return q.Where("1 = 0")
		},
	}
}

// Only builds a scope with a condition of your own.
//
//	nitro.Only("the teacher's courses", func(q *bun.SelectQuery) *bun.SelectQuery {
//	    return q.Where(`EXISTS (SELECT 1 FROM section_subjects ss
//	        WHERE ss.section_id = e.section_id AND ss.teacher_id = ?)`, staffID)
//	})
//
// A nil fn denies every row. A scope that lost its condition — a branch that
// forgot to build it — must show nothing, never everything.
func Only(name string, fn func(*bun.SelectQuery) *bun.SelectQuery) Scope {
	if fn == nil {
		return Nothing(name)
	}
	return Scope{Name: name, apply: fn}
}

// Where is the shortcut for the ordinary case: one condition and its arguments.
func Where(name, expr string, args ...any) Scope {
	return Only(name, func(q *bun.SelectQuery) *bun.SelectQuery {
		return q.Where(expr, args...)
	})
}

// Apply narrows the query.
//
// A zero Scope — `var s Scope`, `Scope{Name: "mine"}`, the value a switch
// without a default returns — DENIES every row. Failing closed is the point:
// a scope nobody built must show nothing, because showing everything is the
// failure no test catches. "Everyone sees everything" is written All().
//
// The condition goes in its own parenthesised group, so an OR inside a scope
// (WhereOr) cannot escape it and widen what the rest of the query allows.
func (s Scope) Apply(q *bun.SelectQuery) *bun.SelectQuery {
	if s.apply == nil {
		return q.Where("1 = 0")
	}
	return q.WhereGroup(" AND ", s.apply)
}

// Denies reports whether this scope lets nothing through. Useful for answering
// "you have none assigned" instead of an empty list with no explanation.
func (s Scope) Denies() bool { return s.denies || s.apply == nil }

// Allows reports whether one specific row falls inside the scope.
//
// This is the piece that prevents the failure that actually happens: the LIST
// filtering correctly and the DETAIL not. It reuses the same rule, so the two
// cannot diverge. Writing the condition twice — once for the list and once for
// "may they open this?" — is how you end up with a record that doesn't appear
// in the list but opens fine by typing the URL.
//
// q is the base query for the table, unfiltered; idCol is the qualified column
// ("stu.id"). Build q with AND conditions only (see Run).
func (s Scope) Allows(ctx context.Context, q *bun.SelectQuery, idCol string, id any) (bool, error) {
	n, err := s.Apply(q).Where("? = ?", bun.Ident(idCol), id).Limit(1).Count(ctx)
	return n > 0, err
}
