package rbac

import (
	"strings"
	"testing"
)

func school() Config {
	return Config{
		Roles: []Role{
			{Key: "principal", Label: "management", Rank: 0},
			{Key: "registrar", Label: "the registrar", Rank: 1},
			{Key: "teacher", Label: "teaching staff", Rank: 2},
			// A parent holds permissions, but is never suggested to anyone:
			// they are not staff.
			{Key: "parent", Label: "families", Rank: 9, NotSuggested: true},
		},
		Actions: map[string]string{
			"docs.void":   "void a document",
			"docs.issue":  "issue official documents",
			"grades.view": "see the grades",
			"term.reopen": "reopen a closed term",
		},
		Grants: map[string][]string{
			"principal": {"docs.void", "docs.issue", "grades.view", "term.reopen"},
			"registrar": {"docs.issue", "grades.view"},
			"teacher":   {"grades.view"},
			"parent":    {"grades.view"},
		},
	}
}

func TestCan(t *testing.T) {
	m := MustNew(school())
	if !m.Can("principal", "docs.void") {
		t.Error("management should be able to void")
	}
	if m.Can("registrar", "docs.void") {
		t.Error("the registrar should NOT be able to void")
	}
	if m.Can("made-up", "grades.view") {
		t.Error("a role that does not exist can do nothing")
	}
	if m.Can("principal", "made.up") {
		t.Error("an action that does not exist can be done by nobody")
	}
}

func TestCanAllAndCanAny(t *testing.T) {
	m := MustNew(school())
	if !m.CanAll("principal", "docs.void", "grades.view") {
		t.Error("management holds both")
	}
	if m.CanAll("registrar", "docs.issue", "docs.void") {
		t.Error("the registrar does not hold docs.void")
	}
	if !m.CanAny("registrar", "docs.void", "grades.view") {
		t.Error("it holds at least one")
	}
}

// The reason this library exists: the refusal says who to ask, and it comes out
// of the matrix, so it cannot fall out of sync.
func TestTheRefusalSaysWhoToAsk(t *testing.T) {
	m := MustNew(school())

	got := m.Explain("docs.void")
	if !strings.Contains(got, "void a document") {
		t.Errorf("does not name the action: %q", got)
	}
	if !strings.Contains(got, "management") {
		t.Errorf("does not say who to ask: %q", got)
	}

	// Several roles: listed in hierarchy order.
	got = m.Explain("docs.issue")
	if !strings.Contains(got, "management or the registrar") {
		t.Errorf("badly enumerated: %q", got)
	}
}

// The wording belongs to the application, not to the library: a refusal is read
// by a person, and only the application knows what language it speaks and in
// what voice.
func TestThePhrasingIsTheApplicationsToChoose(t *testing.T) {
	cfg := school()
	cfg.Phrases = Phrases{
		NoOne: "No puedes %s, y ahora mismo no puede nadie.",
		One:   "No puedes %s. Lo puede hacer %s.",
		Many:  "No puedes %s. Lo pueden hacer %s.",
		Or:    "o",
	}
	cfg.Actions["docs.void"] = "anular un documento"
	cfg.Roles[0].Label = "dirección"

	got := MustNew(cfg).Explain("docs.void")
	if got != "No puedes anular un documento. Lo puede hacer dirección." {
		t.Errorf("did not honour the supplied phrasing: %q", got)
	}
}

// A parent is NOT suggested even though they hold the permission: telling a
// registrar "ask the families" makes no sense.
func TestNonStaffIsNotSuggested(t *testing.T) {
	m := MustNew(school())
	for _, r := range m.RolesWith("grades.view") {
		if r == "families" {
			t.Fatal("a role marked NotSuggested was suggested")
		}
	}
	if got := m.Explain("grades.view"); strings.Contains(got, "families") {
		t.Errorf("the explanation suggests the families: %q", got)
	}
}

func TestOnlyOne(t *testing.T) {
	m := MustNew(school())
	if who, only := m.OnlyOne("term.reopen"); !only || who != "management" {
		t.Errorf("term.reopen should be management only, got %q/%v", who, only)
	}
	if _, only := m.OnlyOne("docs.issue"); only {
		t.Error("docs.issue is held by two roles")
	}
}

// That NOBODY can do something is almost always a configuration mistake. Saying
// so stops someone spending half an hour hunting for who to ask.
func TestWhenNobodyCanItSaysSo(t *testing.T) {
	cfg := school()
	cfg.Grants = map[string][]string{"parent": {"grades.view"}}
	cfg.Actions = map[string]string{"grades.view": "see the grades"}
	cfg.Roles = []Role{{Key: "parent", Label: "families", NotSuggested: true}}

	got := New(cfg).Explain("grades.view")
	if !strings.Contains(got, "nobody can") {
		t.Errorf("does not warn that nobody can: %q", got)
	}
}

// ---- Validate: the discipline travels with the library ----

func TestValidateAcceptsAHealthyCatalog(t *testing.T) {
	if err := Validate(school()); err != nil {
		t.Fatalf("a healthy catalog should not fail: %v", err)
	}
}

func TestValidateCatchesTheUnlabeledAction(t *testing.T) {
	cfg := school()
	cfg.Grants["principal"] = append(cfg.Grants["principal"], "billing.void")
	err := Validate(cfg)
	if err == nil {
		t.Fatal("a granted action with no label should fail")
	}
	if !strings.Contains(err.Error(), "billing.void") {
		t.Errorf("does not say which one: %v", err)
	}
}

// The typo that makes a permission NEVER be granted while nobody understands
// why.
func TestValidateCatchesTheMisspelledAction(t *testing.T) {
	cfg := school()
	cfg.Grants["registrar"] = []string{"docs.isue", "grades.view"}
	err := Validate(cfg)
	if err == nil || !strings.Contains(err.Error(), "docs.isue") {
		t.Fatalf("did not catch the misspelled action: %v", err)
	}
}

func TestValidateCatchesTheOrphanLabel(t *testing.T) {
	cfg := school()
	cfg.Actions["docs.sign"] = "sign documents"
	err := Validate(cfg)
	if err == nil || !strings.Contains(err.Error(), "docs.sign") {
		t.Fatalf("did not catch the orphan label: %v", err)
	}
}

// Labels are read inside "You can't …", so one with a capital or a trailing
// period breaks the sentence.
func TestValidateCatchesTheLabelThatBreaksTheSentence(t *testing.T) {
	for _, bad := range []string{"Void a document", "void a document."} {
		cfg := school()
		cfg.Actions["docs.void"] = bad
		if err := Validate(cfg); err == nil {
			t.Errorf("accepted the label %q", bad)
		}
	}
}

func TestValidateCatchesThePhantomRole(t *testing.T) {
	cfg := school()
	cfg.Grants["coordinator"] = []string{"grades.view"}
	err := Validate(cfg)
	if err == nil || !strings.Contains(err.Error(), "coordinator") {
		t.Fatalf("did not catch the role that grants without being declared: %v", err)
	}
}

func TestMustNewPanicsOnABadCatalog(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("MustNew should panic on an inconsistent catalog")
		}
	}()
	cfg := school()
	cfg.Grants["principal"] = append(cfg.Grants["principal"], "no.label")
	MustNew(cfg)
}

// A user whose role failed to load ("") can do nothing, even if the catalog
// granted something under "" by mistake and nobody ran Validate.
func TestAnEmptyRoleCanDoNothing(t *testing.T) {
	m := New(Config{Roles: []Role{{Key: "", Label: "nobody"}}, Actions: map[string]string{"doc.void": "void a document"},
		Grants: map[string][]string{"": {"doc.void"}}})
	if m.Can("", "doc.void") {
		t.Fatal("the empty role was granted a permission")
	}
}

func TestPhrasesMustTakeTheRightArguments(t *testing.T) {
	cfg := Config{Roles: []Role{{Key: "a", Label: "management"}}, Actions: map[string]string{"doc.void": "void a document"},
		Grants:  map[string][]string{"a": {"doc.void"}},
		Phrases: Phrases{One: "No puedes %s."}} // missing the role
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "Phrases.One") {
		t.Fatalf("a phrase with a missing %%s passed: %v", err)
	}
}
