package throttle

import (
	"strconv"
	"testing"
)

func BenchmarkAttempt(b *testing.B) {
	th := New()
	keys := make([]string, 1024)
	for i := range keys {
		keys[i] = Key("user"+strconv.Itoa(i)+"@example.com", "198.51.100."+strconv.Itoa(i%250))
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		k := keys[i%len(keys)]
		if ok, _ := th.Attempt(k, fixedNow); ok {
			th.Success(k)
		}
		i++
	}
}

func BenchmarkBlocked(b *testing.B) {
	th := New()
	k := Key("ana@example.com", "198.51.100.7")
	th.Attempt(k, fixedNow)
	b.ReportAllocs()
	for b.Loop() {
		th.Blocked(k, fixedNow)
	}
}

// The brake sits in front of every login. Checking a key it already tracks
// allocates nothing; a regression here is memory spent per attempt.
func TestBlockedAllocatesNothing(t *testing.T) {
	th := New()
	k := Key("ana@example.com", "198.51.100.7")
	th.Attempt(k, fixedNow)
	if n := testing.AllocsPerRun(1000, func() { th.Blocked(k, fixedNow) }); n != 0 {
		t.Fatalf("Blocked allocates %v times per call", n)
	}
}
