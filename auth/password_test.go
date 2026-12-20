package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse battery staple") || CheckPassword(h, "wrong") {
		t.Fatal("round trip broken")
	}
}

// bcrypt reads only 72 bytes. A longer password never matches, or any two
// passwords sharing their first 72 bytes would open the same account.
func TestALongerPasswordNeverMatches(t *testing.T) {
	base := strings.Repeat("x", MaxPasswordBytes)
	h, err := HashPassword(base)
	if err != nil {
		t.Fatal(err)
	}
	if CheckPassword(h, base+"anything else") {
		t.Fatal("a password longer than 72 bytes matched on its first 72")
	}
}

// Hashing more than 72 bytes would store a hash of the first 72: the user
// believes the whole password protects the account, and only part of it does.
func TestHashPasswordRefusesMoreThan72Bytes(t *testing.T) {
	if _, err := HashPassword(strings.Repeat("x", MaxPasswordBytes)); err != nil {
		t.Fatalf("exactly 72 bytes: %v", err)
	}
	for name, plain := range map[string]string{
		"73 ASCII bytes": strings.Repeat("x", MaxPasswordBytes+1),
		// 25 characters, 75 bytes: the limit counts bytes, not characters.
		"multi-byte":   strings.Repeat("€", 25),
		"far too long": strings.Repeat("x", 1<<20),
	} {
		h, err := HashPassword(plain)
		if !errors.Is(err, ErrPasswordTooLong) {
			t.Errorf("%s: err = %v, want ErrPasswordTooLong", name, err)
		}
		if h != "" {
			t.Errorf("%s: returned a hash anyway", name)
		}
	}
}

// The dummy check only hides who has an account if it costs what checking a
// stored hash costs, and the stored hashes are HashPassword's.
func TestTheDummyHashCostsWhatAStoredOneDoes(t *testing.T) {
	h, _ := HashPassword("secret")
	stored, err := bcrypt.Cost([]byte(h))
	if err != nil {
		t.Fatal(err)
	}
	dummy, err := bcrypt.Cost(dummyHash)
	if err != nil {
		t.Fatal(err)
	}
	if dummy != stored || dummy != Cost {
		t.Fatalf("dummy cost %d, stored cost %d, Cost %d", dummy, stored, Cost)
	}
}

// A login for an account that does not exist must take as long as one that
// does, or the response time lists who has an account.
func TestCheckingWithoutAUserTakesTheSameTime(t *testing.T) {
	h, _ := HashPassword("secret")
	// No warm-up call: the first one must already cost the same.
	start := time.Now()
	CheckPassword(h, "wrong")
	real := time.Since(start)
	start = time.Now()
	if CheckPasswordWithoutUser("wrong") {
		t.Fatal("it returned true")
	}
	fake := time.Since(start)
	if fake < real/2 || fake > real*2 {
		t.Errorf("no user: %v, real user: %v", fake, real)
	}
}
