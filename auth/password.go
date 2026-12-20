// Package auth holds the authentication and permission pieces that do not
// depend on any schema: the catalog of roles and actions, the explanation of a
// refusal, the login brute-force brake, and password hashing.
//
// What it does NOT ship is middleware. Resolving session → user → membership →
// tenant depends on how each database is shaped, and making that generic with
// interfaces costs more complexity than it saves: it is two hundred lines each
// application writes once and never touches again.
package auth

import (
	"crypto/rand"

	"golang.org/x/crypto/bcrypt"
)

// MaxPasswordBytes is bcrypt's limit. HashPassword refuses anything longer;
// CheckPassword never matches it, because bcrypt would compare only the first
// 72 bytes and two different long passwords sharing them would both open the
// account.
const MaxPasswordBytes = 72

// Cost is the bcrypt cost HashPassword uses, and the cost of the check
// CheckPasswordWithoutUser spends. The cost is the point: it is what makes
// trying stolen passwords expensive. Raising it makes login slower for
// everyone, so the library's own default stands.
const Cost = bcrypt.DefaultCost

// ErrPasswordTooLong is what HashPassword returns for more than
// MaxPasswordBytes bytes. Tell the user the limit; never cut the password.
var ErrPasswordTooLong = bcrypt.ErrPasswordTooLong

// HashPassword hashes with bcrypt at Cost.
func HashPassword(plain string) (string, error) {
	// bcrypt refuses it too, in the versions this module requires; checking
	// here keeps the promise whatever version a build ends up with.
	if len(plain) > MaxPasswordBytes {
		return "", ErrPasswordTooLong
	}
	b, err := bcrypt.GenerateFromPassword([]byte(plain), Cost)
	return string(b), err
}

// CheckPassword compares in constant time, which is what bcrypt does
// internally: comparing hashes with == leaks information through response time.
//
// It returns a bool and not an error on purpose. The caller can only do one
// thing with the answer, and an error invites distinguishing "does not match"
// from "the hash is corrupt" — a distinction you must never expose to whoever
// is trying to get in.
func CheckPassword(hash, plain string) bool {
	if len(plain) > MaxPasswordBytes {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

// CheckPasswordWithoutUser spends the time of a real check and returns false.
// Call it when the login names a user that does not exist, or one without a
// password.
//
// Without it, a wrong password for a real account takes bcrypt's ~60 ms and a
// made-up account answers in microseconds: the response time tells an attacker
// which addresses have accounts, and the error message saying the same thing
// for both does not help.
//
// It only hides that if it costs what a real check costs. It checks against a
// hash made at Cost, so the stored hashes must be at Cost too, which they are
// when HashPassword made them. Hashes imported from elsewhere, or made at
// another cost, answer in a different time than this does and give the list
// back: find them with bcrypt.Cost and rehash them at the next login.
//
// The hash it checks against is made when the program starts, so the first
// login does not pay for making it.
func CheckPasswordWithoutUser(plain string) bool {
	if len(plain) > MaxPasswordBytes {
		plain = plain[:MaxPasswordBytes]
	}
	_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(plain))
	return false
}

// dummyHash is a real bcrypt hash at Cost of a password nobody knows: random
// bytes, made again on every start.
var dummyHash = func() []byte {
	h, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), Cost)
	if err != nil {
		panic(err)
	}
	return h
}()
