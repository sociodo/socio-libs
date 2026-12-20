// Package rbac is role-based permissions, and above all the EXPLANATION of a
// refusal.
//
// Checking a permission is the easy part: a map. What almost no system does is
// answer the next question. When someone is told "you don't have permission",
// what they need to know is WHO TO ASK, and that sentence ends up hand-written
// on every screen, where it falls out of sync the moment the matrix changes.
//
// Here it comes out of the matrix itself: the day management stops being able
// to void a document, the message stops saying "ask management" without anyone
// touching it.
package rbac

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Role is one role in the system.
type Role struct {
	// Key is what gets stored in the database and never changes.
	Key string
	// Label is how it is named on screen: "Registrar".
	Label string
	// Rank orders the hierarchy when listing who can do something. Lower goes
	// first: the more senior role is suggested sooner.
	Rank int
	// NotSuggested keeps this role out of the suggestions when explaining a
	// refusal, even though it holds the permission. A parent may be allowed to
	// see grades, but telling a registrar "ask a parent" makes no sense: they
	// are not staff.
	NotSuggested bool
}

// Phrases is the wording Explain produces.
//
// The zero value uses the English defaults below. An application that speaks to
// its users in another language — or simply in another voice — sets its own.
// The library ships the mechanism, not the tone: these sentences are read by a
// person who has just been told no, and only the application knows how it talks
// to that person.
type Phrases struct {
	// NoOne is formatted with the action label.
	NoOne string
	// One is formatted with the action label and the single role that holds it.
	One string
	// Many is formatted with the action label and the list of roles, already
	// joined using Or.
	Many string
	// Or joins the last two names of a list: "a, b or c".
	Or string
}

var defaultPhrases = Phrases{
	NoOne: "You can't %s, and right now nobody can.",
	One:   "You can't %s. %s can.",
	Many:  "You can't %s. %s can.",
	Or:    "or",
}

func (p Phrases) withDefaults() Phrases {
	if p.NoOne == "" {
		p.NoOne = defaultPhrases.NoOne
	}
	if p.One == "" {
		p.One = defaultPhrases.One
	}
	if p.Many == "" {
		p.Many = defaultPhrases.Many
	}
	if p.Or == "" {
		p.Or = defaultPhrases.Or
	}
	return p
}

// Config describes the whole permission system.
type Config struct {
	Roles []Role
	// Actions maps action → how it is named on screen. The key is
	// "module.action"; the label is read inside a sentence: "see the grades",
	// not "See grades".
	Actions map[string]string
	// Grants maps role → the actions it can perform.
	Grants map[string][]string
	// Phrases overrides the wording of Explain. Optional.
	Phrases Phrases
}

// Matrix resolves permissions and explains refusals.
type Matrix struct {
	roles   []Role
	byKey   map[string]Role
	actions map[string]string
	grants  map[string]map[string]bool
	phrases Phrases
}

// New builds the matrix. It does NOT validate: use Validate for that, at start-up.
func New(cfg Config) *Matrix {
	m := &Matrix{
		roles:   append([]Role(nil), cfg.Roles...),
		byKey:   make(map[string]Role, len(cfg.Roles)),
		actions: map[string]string{},
		grants:  map[string]map[string]bool{},
		phrases: cfg.Phrases.withDefaults(),
	}
	for _, r := range cfg.Roles {
		m.byKey[r.Key] = r
	}
	for a, label := range cfg.Actions {
		m.actions[a] = label
	}
	for role, actions := range cfg.Grants {
		set := make(map[string]bool, len(actions))
		for _, a := range actions {
			set[a] = true
		}
		m.grants[role] = set
	}
	sort.SliceStable(m.roles, func(i, j int) bool { return m.roles[i].Rank < m.roles[j].Rank })
	return m
}

// Can is the usual question.
//
// An empty role can do nothing, whatever the catalog says: a user whose role
// failed to load must not inherit a grant someone wrote under "" by mistake.
func (m *Matrix) Can(role, action string) bool {
	if role == "" {
		return false
	}
	return m.grants[role][action]
}

// CanAll requires every one of them. A screen that shows grades AND billing
// asks for both, instead of inventing an intermediate role that merges them.
func (m *Matrix) CanAll(role string, actions ...string) bool {
	for _, a := range actions {
		if !m.Can(role, a) {
			return false
		}
	}
	return true
}

// CanAny requires at least one.
func (m *Matrix) CanAny(role string, actions ...string) bool {
	for _, a := range actions {
		if m.Can(role, a) {
			return true
		}
	}
	return false
}

// ActionLabel names the action. If it is missing it returns the key: ugly, but
// honest, and Validate catches it before it ever reaches a screen.
func (m *Matrix) ActionLabel(action string) string {
	if l, ok := m.actions[action]; ok {
		return l
	}
	return action
}

// RolesWith returns, already labelled and in hierarchy order, the roles that DO
// hold the action and that it makes sense to ask.
func (m *Matrix) RolesWith(action string) []string {
	var out []string
	for _, r := range m.roles {
		if r.NotSuggested || !m.Can(r.Key, action) {
			continue
		}
		out = append(out, r.Label)
	}
	return out
}

// OnlyOne reports whether the action is reserved to a single role. That case
// deserves a more direct message than listing a one-item list.
func (m *Matrix) OnlyOne(action string) (string, bool) {
	rs := m.RolesWith(action)
	if len(rs) == 1 {
		return rs[0], true
	}
	return "", false
}

// Explain is the sentence shown to whoever has just been told no.
//
//	"You can't void a document. Management can."
//
// It comes out of the matrix, so it cannot fall out of sync: the day management
// loses that permission, the sentence changes on its own.
func (m *Matrix) Explain(action string) string {
	holders := m.RolesWith(action)
	label := m.ActionLabel(action)

	switch len(holders) {
	case 0:
		// Nobody can: this is almost always a configuration mistake, and saying
		// so stops someone spending half an hour hunting for who to ask.
		return fmt.Sprintf(m.phrases.NoOne, label)
	case 1:
		return fmt.Sprintf(m.phrases.One, label, holders[0])
	}
	return fmt.Sprintf(m.phrases.Many, label, enumerate(holders, m.phrases.Or))
}

// enumerate builds "management, registrar or finance".
func enumerate(xs []string, or string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " " + or + " " + xs[len(xs)-1]
}

// Validate checks that the catalog is sound. Call it AT START-UP, not in a
// test, so the discipline travels with the library instead of having to be
// rewritten in every project.
//
// What it requires, and why:
//
//   - Every granted action has a label. Without one the screen shows
//     "docs.void", which is the name we gave it and means nothing to the person
//     reading it.
//   - No orphan labels. A label for an action that no longer exists means
//     someone deleted it halfway, or misspelled it and the real permission was
//     left nameless.
//   - No role grants actions missing from the catalog. That is the typo that
//     makes a permission NEVER be granted while nobody understands why.
//   - Labels are read inside a sentence: "You can't see the grades". One that
//     starts with a capital or ends in a period breaks the sentence.
func Validate(cfg Config) error {
	var problems []string

	roles := map[string]bool{}
	for _, r := range cfg.Roles {
		if r.Key == "" || r.Label == "" {
			problems = append(problems, fmt.Sprintf("role with no key or no label: %+v", r))
		}
		if roles[r.Key] {
			problems = append(problems, fmt.Sprintf("role %q is repeated", r.Key))
		}
		roles[r.Key] = true
	}

	granted := map[string]bool{}
	for role, actions := range cfg.Grants {
		if !roles[role] {
			problems = append(problems,
				fmt.Sprintf("%q grants permissions and is not in Roles", role))
		}
		for _, a := range actions {
			granted[a] = true
			if _, ok := cfg.Actions[a]; !ok {
				problems = append(problems,
					fmt.Sprintf("%q grants %q, which is not in Actions: that permission is never granted", role, a))
			}
		}
	}

	for a, label := range cfg.Actions {
		if label == "" {
			problems = append(problems, fmt.Sprintf("%q has no label: the screen would show the key", a))
			continue
		}
		if r := []rune(label)[0]; unicode.IsUpper(r) {
			problems = append(problems,
				fmt.Sprintf("the label of %q starts with a capital (%q): it is read inside \"You can't …\"", a, label))
		}
		if strings.HasSuffix(label, ".") {
			problems = append(problems,
				fmt.Sprintf("the label of %q ends in a period (%q): the sentence adds its own", a, label))
		}
		if !granted[a] {
			problems = append(problems,
				fmt.Sprintf("%q has a label and no role grants it: is it dead, or is the grant missing?", a))
		}
	}

	// Each phrase must take exactly the arguments Explain passes; a wrong
	// count prints "%!s(MISSING)" to the person who was just told no.
	for name, c := range map[string]struct {
		phrase string
		args   int
	}{"NoOne": {cfg.Phrases.NoOne, 1}, "One": {cfg.Phrases.One, 2}, "Many": {cfg.Phrases.Many, 2}} {
		if c.phrase == "" {
			continue
		}
		args := []any{"x", "y"}[:c.args]
		if out := fmt.Sprintf(c.phrase, args...); strings.Contains(out, "%!") {
			problems = append(problems,
				fmt.Sprintf("Phrases.%s must take exactly %d %%s: %q", name, c.args, c.phrase))
		}
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("inconsistent permission catalog:\n  - %s",
			strings.Join(problems, "\n  - "))
	}
	return nil
}

// MustNew builds and validates. Meant for a package-level variable: a
// misspelled catalog brings start-up down, which is when you want to find out —
// not when someone gets a "you can't" with no explanation.
func MustNew(cfg Config) *Matrix {
	if err := Validate(cfg); err != nil {
		panic(err)
	}
	return New(cfg)
}
