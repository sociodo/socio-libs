package rbac

import "testing"

func BenchmarkCan(b *testing.B) {
	m := New(school())
	b.ReportAllocs()
	for b.Loop() {
		m.Can("teacher", "grades.view")
	}
}

func BenchmarkExplain(b *testing.B) {
	m := New(school())
	b.ReportAllocs()
	for b.Loop() {
		_ = m.Explain("docs.void")
	}
}

// Can runs on every request, for every button on the page: it allocates
// nothing.
func TestCanAllocatesNothing(t *testing.T) {
	m := New(school())
	if n := testing.AllocsPerRun(1000, func() { m.Can("teacher", "grades.view") }); n != 0 {
		t.Fatalf("Can allocates %v times per call", n)
	}
}
