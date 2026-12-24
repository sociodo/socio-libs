package i18n

import (
	"context"
	"testing"
	"time"
)

func TestDate(t *testing.T) {
	b := testBundle(t)
	es := b.Context(context.Background(), "es-DO")
	en := b.Context(context.Background(), "en")
	none := context.Background()
	when := time.Date(2026, 9, 22, 14, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		ctx   context.Context
		style DateStyle
		want  string
	}{
		{es, DateLong, "22 de septiembre de 2026"},
		{es, DateShort, "22 sep 2026"},
		{es, DateShortTime, "22 sep 14:30"},
		{en, DateLong, "September 22, 2026"},
		{en, DateShort, "Sep 22, 2026"},
		{en, DateShortTime, "Sep 22, 2:30 PM"},
		{none, DateLong, "2026-09-22"},
		{none, DateShort, "2026-09-22"},
		{none, DateShortTime, "2026-09-22 14:30"},
	} {
		if got := Date(c.ctx, when, c.style); got != c.want {
			t.Errorf("Date(%s, %d) = %q, want %q", Language(c.ctx), c.style, got, c.want)
		}
	}
	if got := Date(es, time.Time{}, DateLong); got != "" {
		t.Errorf("zero time = %q", got)
	}
}

// Every month, because a wrong index only shows in one of them.
func TestEveryMonthHasItsName(t *testing.T) {
	es := testBundle(t).Context(context.Background(), "es-DO")
	short := []string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
	long := []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}
	for m := 1; m <= 12; m++ {
		d := time.Date(2026, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
		if got, want := Date(es, d, DateShort), "1 "+short[m-1]+" 2026"; got != want {
			t.Errorf("month %d short = %q, want %q", m, got, want)
		}
		if got, want := Date(es, d, DateLong), "1 de "+long[m-1]+" de 2026"; got != want {
			t.Errorf("month %d long = %q, want %q", m, got, want)
		}
	}
}

// The date is written in its own location: converting is the caller's job.
func TestDateKeepsTheLocation(t *testing.T) {
	es := testBundle(t).Context(context.Background(), "es-DO")
	zone := time.FixedZone("UTC-4", -4*60*60)
	utc := time.Date(2026, 9, 22, 3, 0, 0, 0, time.UTC)
	if got := Date(es, utc.In(zone), DateShortTime); got != "21 sep 23:00" {
		t.Errorf("got %q", got)
	}
}

func TestMoney(t *testing.T) {
	b := testBundle(t)
	es := b.Context(context.Background(), "es-DO")
	en := b.Context(context.Background(), "en")
	none := context.Background()
	for _, c := range []struct {
		ctx    context.Context
		amount int64
		code   string
		want   string
	}{
		{es, 152050, "DOP", "RD$ 1,520.50"},
		{es, 152000, "DOP", "RD$ 1,520.00"},
		{es, -152050, "DOP", "RD$ -1,520.50"},
		{es, 5, "USD", "US$ 0.05"},
		{en, 152050, "DOP", "DOP 1,520.50"},
		{en, 152050, "USD", "$ 1,520.50"},
		{en, 1500, "JPY", "¥ 1,500"}, // no decimals in yen: 1500 is 1500 yen
		{none, 152050, "DOP", "DOP 1,520.50"},
		{es, 152050, "XYZ", "XYZ 1520.50"},
		{es, 900719925474099, "DOP", "RD$ 9,007,199,254,740.99"},
	} {
		if got := Money(c.ctx, c.amount, c.code); got != c.want {
			t.Errorf("Money(%s, %d, %s) = %q, want %q", Language(c.ctx), c.amount, c.code, got, c.want)
		}
	}
}
