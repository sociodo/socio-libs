package i18n_test

import (
	"context"
	"fmt"
	"time"

	"github.com/sociodo/socio-libs/i18n"
)

// The application writes in Spanish and translates into English. The English
// catalog is usually a file embedded with //go:embed; cmd/i18n writes it.
func Example() {
	en, err := i18n.ParseCatalog([]byte(`{
	  "language": "en",
	  "messages": [
	    {"source": "Hola, {name}", "text": "Hello, {name}"},
	    {"source": "{n} reservación", "source_plural": "{n} reservaciones",
	     "forms": {"one": "{n} reservation", "other": "{n} reservations"}}
	  ]
	}`))
	if err != nil {
		panic(err)
	}
	b := i18n.MustNew(i18n.Config{Source: "es-DO", Catalogs: []i18n.Catalog{en}})
	// In a server, b.Middleware does this for each request.
	checkIn := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	for _, lang := range []string{"es-DO", "en"} {
		ctx := b.Context(context.Background(), lang)
		fmt.Println(i18n.T(ctx, "Hola, {name}", "name", "Ana"))
		fmt.Println(i18n.N(ctx, "{n} reservación", "{n} reservaciones", 3))
		fmt.Println(i18n.Date(ctx, checkIn, i18n.DateLong))
		fmt.Println(i18n.Money(ctx, 1520050, "DOP"))
	}
	// Output:
	// Hola, Ana
	// 3 reservaciones
	// 23 de diciembre de 2026
	// RD$ 15,200.50
	// Hello, Ana
	// 3 reservations
	// December 23, 2026
	// DOP 15,200.50
}
