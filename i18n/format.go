package i18n

import (
	"context"
	"fmt"
	"math"
	"time"

	"golang.org/x/text/currency"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Dates in Spanish and English.
//
// Go does not translate month names: its layouts are a reference date, and
// anything that is not part of that reference is printed as written. "02 ene
// 15:04" as a layout does not give "22 sep" on the 22nd of September; it
// gives "22 ene", always, because "ene" is literal text and the month is
// never printed. It reached a production dashboard that way: three scheduled
// tasks dated in January in late September. Nothing broke, and the result
// still looked like a date.

// DateStyle is how much of a date Date writes.
type DateStyle int

const (
	// DateLong: "22 de septiembre de 2026", "September 22, 2026". The
	// form for documents.
	DateLong DateStyle = iota
	// DateShort: "22 sep 2026", "Sep 22, 2026". The form for tables.
	DateShort
	// DateShortTime: "22 sep 14:30", "Sep 22, 2:30 PM". For what happened
	// recently, when the year goes without saying.
	DateShortTime
)

var (
	monthsES      = [...]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}
	shortMonthsES = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
)

var (
	spanish = language.MustParseBase("es")
	english = language.MustParseBase("en")
)

// Date writes t in the language of ctx: Spanish for any Spanish, English
// (United States order) for any English. Other languages, and a context
// without one, get ISO 8601: "2026-09-22", "2026-09-22 14:30". The zero time
// is "".
//
// t is written in its own location. The hour a person expects is the one on
// their wall: convert with t.In(zone) first, or a task scheduled at 3 in the
// morning shows at 7 and nobody understands why.
func Date(ctx context.Context, t time.Time, style DateStyle) string {
	if t.IsZero() {
		return ""
	}
	var base language.Base
	if l := from(ctx); l != nil {
		base, _ = l.tag.Base()
	}
	switch base {
	case spanish:
		switch style {
		case DateShort:
			return fmt.Sprintf("%d %s %d", t.Day(), shortMonthsES[t.Month()-1], t.Year())
		case DateShortTime:
			return fmt.Sprintf("%d %s %02d:%02d", t.Day(), shortMonthsES[t.Month()-1], t.Hour(), t.Minute())
		}
		return fmt.Sprintf("%d de %s de %d", t.Day(), monthsES[t.Month()-1], t.Year())
	case english:
		switch style {
		case DateShort:
			return t.Format("Jan 2, 2006")
		case DateShortTime:
			return t.Format("Jan 2, 3:04 PM")
		}
		return t.Format("January 2, 2006")
	}
	if style == DateShortTime {
		return t.Format("2006-01-02 15:04")
	}
	return t.Format(time.DateOnly)
}

// Money writes an amount of a currency in the language of ctx, with the
// currency's symbol there and its decimals: RD$ 1,520.50 in es-DO, DOP
// 1,520.50 in English, US$ in Spanish and $ in English for dollars.
//
// The amount is in the currency's smallest unit (cents), an integer: money in
// a float does not add up (0.1 + 0.2 is not 0.3), and in a cash register
// that is a peso nobody can find. It is exact up to 2^53 units. code is the
// ISO 4217 code, "DOP"; an unknown one is written before the bare number.
func Money(ctx context.Context, amount int64, code string) string {
	p := undPrinter
	if l := from(ctx); l != nil {
		p = l.printer
	}
	unit, err := currency.ParseISO(code)
	if err != nil {
		return fmt.Sprintf("%s %.2f", code, float64(amount)/100)
	}
	scale, _ := currency.Standard.Rounding(unit)
	return p.Sprint(currency.Symbol(unit.Amount(float64(amount) / math.Pow10(scale))))
}

var undPrinter = message.NewPrinter(language.Und)
