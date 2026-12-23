package i18n

import (
	"context"
	"testing"
)

// T runs for every text of every page, so it must not allocate for a text
// without variables, translated or not.
func TestTAllocations(t *testing.T) {
	b := testBundle(t)
	en := b.Context(context.Background(), "en")
	es := b.Context(context.Background(), "es-DO")
	for name, c := range map[string]struct {
		f   func()
		max float64
	}{
		"translated":        {func() { _ = T(en, "Guardar") }, 0},
		"source":            {func() { _ = T(es, "Guardar") }, 0},
		"no language":       {func() { _ = T(context.Background(), "Guardar") }, 0},
		"one string var":    {func() { _ = T(en, "Hola, {name}", "name", "Ana") }, 2},
		"context":           {func() { _ = C(en, "agenda", "Cita") }, 0},
		"plural translated": {func() { _ = N(en, "{n} paciente", "{n} pacientes", 1234) }, 12}, // the number, formatted by x/text
	} {
		if got := testing.AllocsPerRun(200, c.f); got > c.max {
			t.Errorf("%s: %v allocations, budget %v", name, got, c.max)
		}
	}
}

func BenchmarkT(b *testing.B) {
	en := testBundle(b).Context(context.Background(), "en")
	b.ReportAllocs()
	for b.Loop() {
		_ = T(en, "Guardar")
	}
}

func BenchmarkTVariable(b *testing.B) {
	en := testBundle(b).Context(context.Background(), "en")
	b.ReportAllocs()
	for b.Loop() {
		_ = T(en, "Hola, {name}", "name", "Ana")
	}
}

func BenchmarkN(b *testing.B) {
	en := testBundle(b).Context(context.Background(), "en")
	b.ReportAllocs()
	for b.Loop() {
		_ = N(en, "{n} paciente", "{n} pacientes", 1234)
	}
}
