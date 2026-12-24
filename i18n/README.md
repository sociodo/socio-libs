# i18n

Translation with the text in the source language as the key, plurals that
follow each language's rules, dates in Spanish and English, money with its
currency's symbol, and the language of each request chosen in one place.

```
go get github.com/sociodo/socio-libs/i18n
```

## Write the text where it is shown

```go
i18n.T(ctx, "Guardar")
i18n.T(ctx, "Hola, {name}", "name", user.Name)
i18n.N(ctx, "{n} paciente", "{n} pacientes", len(patients))
i18n.C(ctx, "agenda", "Cita") // the same word means something else elsewhere
i18n.Date(ctx, stay.CheckIn, i18n.DateLong) // 23 de diciembre de 2026
i18n.Money(ctx, invoice.TotalCents, "DOP")  // RD$ 15,200.50
```

There are no keys to invent: the source text is the key, and the source
language needs no catalog. A text without a translation comes out in the
source language, never as a key or a blank. Variables are named, so a
translator can move them: `"{who} pagó {amount}"` becomes `"{amount} paid by
{who}"`.

`N` picks the form with the CLDR plural rules of the language
(`golang.org/x/text`): Spanish and English have two forms, Russian four,
Japanese one. A text that is translated later through a variable is marked
where it is written with `i18n.Mark("Propiedades")`, so the extractor finds
it.

## Catalogs: one JSON file per other language

```json
{
  "language": "en",
  "messages": [
    {"source": "Guardar", "text": "Save"},
    {"context": "agenda", "source": "Cita", "text": "Appointment"},
    {"source": "{n} paciente", "source_plural": "{n} pacientes",
     "forms": {"one": "{n} patient", "other": "{n} patients"}}
  ]
}
```

```go
//go:embed locales/en.json
var enJSON []byte

en, err := i18n.ParseCatalog(enJSON)
bundle, err := i18n.New(i18n.Config{Source: "es-DO", Catalogs: []i18n.Catalog{en}})
```

`ParseCatalog` and `New` reject at start-up what would break a page later:
a translation with a variable the source does not have, a plural form that is
not a CLDR category, the same text twice.

## The language of each request

```go
handler = bundle.Middleware(func(r *http.Request) i18n.User {
	u := auth.UserFrom(r.Context())
	if u == nil {
		return i18n.User{}
	}
	return i18n.User{SignedIn: true, Language: u.Locale}
})(handler)
```

The order: `?lang=`, the signed-in user's saved preference, a cookie
(anonymous visitors only), `Accept-Language`, and the source language. A value
that names no language of the bundle is skipped. When an anonymous visitor
picks a language with `?lang=`, the middleware remembers it in the cookie
(HttpOnly, SameSite=Lax, Secure). Saving a signed-in user's choice is the
application's job.

Outside a request — jobs, emails, tests — `bundle.Context(ctx, "en")` sets
the language. With none set, `T`, `N` and `C` return the source text and
`Date` and `Money` use neutral formats (ISO 8601, the currency code).

## cmd/i18n: extract, and keep the unmarked texts from growing

```
go run github.com/sociodo/socio-libs/i18n/cmd/i18n extract locales/en.json
go run github.com/sociodo/socio-libs/i18n/cmd/i18n extract -check locales/en.json   # CI
go run github.com/sociodo/socio-libs/i18n/cmd/i18n lint -update                     # once
go run github.com/sociodo/socio-libs/i18n/cmd/i18n lint                             # CI
```

`extract` finds the texts in `.go` and `.templ` files and updates each
catalog: translations of texts still in use stay, new texts come in empty
(with every plural form the language needs), texts nothing uses go. With
`-check` it fails when a catalog is out of date.

`lint` counts, per `.templ` file, the texts a user sees written as they are:
text between tags, and `alt`, `title`, `placeholder`, `aria-label`… It
fails when a file has more than `i18n-lint.json` allows, and also when it has
fewer, so that the baseline comes down in the same change: the count only goes
down. `translate="no"` on an element skips it (names, codes). `-v` lists the
texts.
