package rbac_test

import (
	"fmt"

	"github.com/sociodo/socio-libs/auth/rbac"
)

// The README shows this example. It is a test so that it cannot drift from
// the API: if it stops compiling or its output changes, `go test` fails.
func ExampleMatrix_Explain() {
	m := rbac.MustNew(rbac.Config{
		Roles: []rbac.Role{
			{Key: "admin", Label: "Admins", Rank: 0},
			{Key: "manager", Label: "Managers", Rank: 1},
			{Key: "viewer", Label: "Viewers", Rank: 2},
		},
		Actions: map[string]string{
			"invoices.view": "see invoices",
			"invoices.void": "void an invoice",
			"keys.create":   "create API keys",
		},
		Grants: map[string][]string{
			"admin":   {"invoices.view", "invoices.void", "keys.create"},
			"manager": {"invoices.view", "invoices.void"},
			"viewer":  {"invoices.view"},
		},
	})

	if !m.Can("viewer", "invoices.void") {
		fmt.Println(m.Explain("invoices.void"))
	}
	if !m.Can("manager", "keys.create") {
		fmt.Println(m.Explain("keys.create"))
	}
	// Output:
	// You can't void an invoice. Admins or Managers can.
	// You can't create API keys. Admins can.
}
