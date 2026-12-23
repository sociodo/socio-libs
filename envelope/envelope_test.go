package envelope

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func keyring(t *testing.T, specs ...string) *Keyring {
	t.Helper()
	k, err := New(Config{Keys: strings.Join(specs, ","), MACKey: macKey(t)})
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func master(t *testing.T, version string) string {
	t.Helper()
	s, err := NewMasterKey(version)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func macKey(t *testing.T) string {
	t.Helper()
	s, err := NewMACKey()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func readJSON(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// ---- What is already stored ----
//
// testdata holds data in the two forms applications already have stored.
// record.json was sealed by the code this package came from. value.json was
// sealed again under neutral names, by the version that opened the original.
// If one of these tests fails, the change breaks data that is in a database:
// change the code, never the file.

func TestReadsRecordsAlreadyStored(t *testing.T) {
	var v struct {
		Keys, Version  string
		Wrapped        []byte
		WrappedContext string `json:"wrapped_context"`
		Values         []struct {
			Context, Plain string
			Sealed         []byte
		}
	}
	readJSON(t, "record.json", &v)
	k := keyring(t, v.Keys)
	dk, err := k.OpenDataKey(v.Version, v.Wrapped, v.WrappedContext)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Values) != 2 {
		t.Fatalf("%d values", len(v.Values))
	}
	for _, x := range v.Values {
		if got, err := dk.Open(x.Sealed, x.Context); err != nil || string(got) != x.Plain {
			t.Errorf("%s: %q %v", x.Context, got, err)
		}
	}
	// And it survives a rotation.
	rotated := keyring(t, master(t, "v2"), v.Keys)
	version, wrapped, err := rotated.Rewrap(v.Version, v.Wrapped, v.WrappedContext)
	if err != nil || version != "v2" {
		t.Fatalf("%q %v", version, err)
	}
	dk, err = rotated.OpenDataKey(version, wrapped, v.WrappedContext)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := dk.Open(v.Values[0].Sealed, v.Values[0].Context); err != nil || string(got) != v.Values[0].Plain {
		t.Errorf("after rotating: %q %v", got, err)
	}
}

func TestReadsValuesAlreadyStored(t *testing.T) {
	var v struct {
		Keys   string
		MACKey string `json:"mac_key"`
		Values []struct {
			Context, Sealed []byte
			Plain           string
			KeyID           string `json:"key_id"`
		}
		MAC struct {
			Context, Sum []byte
			Value        string
		}
	}
	readJSON(t, "value.json", &v)
	k, err := New(Config{Keys: v.Keys, MACKey: v.MACKey})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Values) != 2 {
		t.Fatalf("%d values", len(v.Values))
	}
	for _, x := range v.Values {
		if id, err := ValueVersion(x.Sealed); err != nil || id != x.KeyID {
			t.Errorf("version %q %v, want %q", id, err, x.KeyID)
		}
		if got, err := k.OpenValue(x.Sealed, string(x.Context)); err != nil || string(got) != x.Plain {
			t.Errorf("%q: %q %v", x.Context, got, err)
		}
		re, changed, err := k.RewrapValue(x.Sealed, string(x.Context))
		if err != nil || changed != (x.KeyID != k.Active()) {
			t.Errorf("rewrap: %v %v", changed, err)
		}
		if got, err := k.OpenValue(re, string(x.Context)); err != nil || string(got) != x.Plain {
			t.Errorf("rewrapped: %q %v", got, err)
		}
	}
	if got, err := k.MAC(string(v.MAC.Context), v.MAC.Value); err != nil || !bytes.Equal(got, v.MAC.Sum) {
		t.Errorf("the hash for searches changed: %x %v", got, err)
	}
}

// ---- Records ----

func TestSealAndOpen(t *testing.T) {
	k := keyring(t, master(t, "v1"))
	dk, version, wrapped, err := k.NewDataKey("issuer/1/key")
	if err != nil || version != "v1" {
		t.Fatalf("%q %v", version, err)
	}
	sealed, err := dk.Seal([]byte("the p12"), "issuer/1/p12")
	if err != nil || bytes.Contains(sealed, []byte("the p12")) {
		t.Fatalf("sealed: %v", err)
	}
	again, err := k.OpenDataKey(version, wrapped, "issuer/1/key")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := again.Open(sealed, "issuer/1/p12")
	if err != nil || string(plain) != "the p12" {
		t.Fatalf("%q %v", plain, err)
	}
	if other, _ := dk.Seal([]byte("the p12"), "issuer/1/p12"); bytes.Equal(other, sealed) {
		t.Fatal("sealed twice the same: the nonce does not change")
	}
	// Every record has its own data key.
	dk2, _, wrapped2, _ := k.NewDataKey("issuer/1/key")
	if bytes.Equal(wrapped, wrapped2) {
		t.Fatal("two equal data keys")
	}
	if _, err := dk2.Open(sealed, "issuer/1/p12"); !errors.Is(err, ErrOpen) {
		t.Fatalf("another data key opened it: %v", err)
	}
}

// The context ties each piece to its record and its role: nothing can be moved
// from one issuer to another, nor from the password to the .p12.
func TestContextBindsToRecord(t *testing.T) {
	k := keyring(t, master(t, "v1"))
	dk, v, wrapped, _ := k.NewDataKey("issuer/1/key")
	sealed, _ := dk.Seal([]byte("secret"), "issuer/1/password")

	if _, err := k.OpenDataKey(v, wrapped, "issuer/2/key"); !errors.Is(err, ErrOpen) {
		t.Fatalf("the wrapped key opened in another issuer: %v", err)
	}
	for _, other := range []string{"issuer/2/password", "issuer/1/p12", ""} {
		if _, err := dk.Open(sealed, other); !errors.Is(err, ErrOpen) {
			t.Fatalf("opened as %q: %v", other, err)
		}
	}
	for i := range sealed {
		bad := bytes.Clone(sealed)
		bad[i] ^= 1
		if _, err := dk.Open(bad, "issuer/1/password"); !errors.Is(err, ErrOpen) {
			t.Fatalf("byte %d altered: %v", i, err)
		}
	}
	for _, short := range [][]byte{nil, {1}, sealed[:minSealLen-1]} {
		if _, err := dk.Open(short, "issuer/1/password"); !errors.Is(err, ErrOpen) {
			t.Fatalf("short (%d): %v", len(short), err)
		}
	}
}

// Rotating: the new key first wraps what is new, the old one still opens its
// own, and Rewrap moves a data key to the active one without touching data.
func TestRotationAndRewrap(t *testing.T) {
	v1, v2 := master(t, "v1"), master(t, "v2")
	before := keyring(t, v1)
	dk, version, wrapped, _ := before.NewDataKey("issuer/1/key")
	sealed, _ := dk.Seal([]byte("p12"), "issuer/1/p12")

	after := keyring(t, v2, v1)
	if after.Active() != "v2" || strings.Join(after.Versions(), ",") != "v2,v1" {
		t.Fatalf("active %q, versions %v", after.Active(), after.Versions())
	}
	if _, err := after.OpenDataKey(version, wrapped, "issuer/1/key"); err != nil {
		t.Fatalf("the old one no longer opens: %v", err)
	}
	newVersion, rewrapped, err := after.Rewrap(version, wrapped, "issuer/1/key")
	if err != nil || newVersion != "v2" {
		t.Fatalf("%q %v", newVersion, err)
	}
	only := keyring(t, v2)
	dk2, err := only.OpenDataKey(newVersion, rewrapped, "issuer/1/key")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := dk2.Open(sealed, "issuer/1/p12"); err != nil || string(plain) != "p12" {
		t.Fatalf("%q %v", plain, err)
	}
	if _, err := only.OpenDataKey(version, wrapped, "issuer/1/key"); !errors.Is(err, ErrUnknownVersion) {
		t.Fatalf("v1's without v1: %v", err)
	}
	// The same version with another key (a wrong configuration) does not open.
	impostor := keyring(t, master(t, "v1"))
	if _, err := impostor.OpenDataKey(version, wrapped, "issuer/1/key"); !errors.Is(err, ErrOpen) {
		t.Fatalf("another key under the same name opened it: %v", err)
	}
}

// ---- Values ----

func TestValue(t *testing.T) {
	k := keyring(t, master(t, "k1"))
	const ctx = "tenants/id_number/7"
	blob, err := k.SealValue([]byte("001-1234567-8"), ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("1234567")) {
		t.Fatal("the blob carries the number in the clear")
	}
	if v, _ := ValueVersion(blob); v != "k1" {
		t.Fatalf("version %q", v)
	}
	if got, err := k.OpenValue(blob, ctx); err != nil || string(got) != "001-1234567-8" {
		t.Fatalf("%q %v", got, err)
	}
	if again, _ := k.SealValue([]byte("001-1234567-8"), ctx); bytes.Equal(blob, again) {
		t.Fatal("the same value sealed twice is equal")
	}
	if _, err := k.SealValue([]byte("x"), ""); err == nil {
		t.Fatal("sealed without a context")
	}
	for _, other := range []string{"tenants/id_number/8", "tenants/notes/7", ""} {
		if _, err := k.OpenValue(blob, other); !errors.Is(err, ErrOpen) {
			t.Errorf("opened as %q: %v", other, err)
		}
	}
	for i := range blob {
		bad := bytes.Clone(blob)
		bad[i] ^= 1
		if _, err := k.OpenValue(bad, ctx); err == nil {
			t.Fatalf("opened with byte %d altered", i)
		}
	}
	for _, bad := range [][]byte{nil, {}, {1}, {2, 2, 'k', '1'}, blob[:20]} {
		if _, err := k.OpenValue(bad, ctx); !errors.Is(err, ErrOpen) {
			t.Errorf("%x: %v", bad, err)
		}
	}
}

func TestValueRotation(t *testing.T) {
	oldKey, newKey := master(t, "k2025"), master(t, "k2026")
	const ctx, plain = "leases/guarantor/7", "402-0000001-2"
	blob, _ := keyring(t, oldKey).SealValue([]byte(plain), ctx)
	after := keyring(t, newKey, oldKey)
	re, changed, err := after.RewrapValue(blob, ctx)
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	if v, _ := ValueVersion(re); v != "k2026" {
		t.Fatalf("rewrapped with %q", v)
	}
	tail := len(plain) + tagSize + nonceSize
	if !bytes.Equal(re[len(re)-tail:], blob[len(blob)-tail:]) {
		t.Fatal("rewrapping touched the value")
	}
	if _, changed, _ := after.RewrapValue(re, ctx); changed {
		t.Fatal("rewrapped what was already under the active key")
	}
	only := keyring(t, newKey)
	if got, err := only.OpenValue(re, ctx); err != nil || string(got) != plain {
		t.Fatalf("without the old key: %q %v", got, err)
	}
	if _, err := only.OpenValue(blob, ctx); !errors.Is(err, ErrUnknownVersion) {
		t.Fatalf("the old one without its key: %v", err)
	}
	if _, _, err := after.RewrapValue(blob, "leases/guarantor/8"); !errors.Is(err, ErrOpen) {
		t.Fatalf("rewrapped outside its row: %v", err)
	}
}

// One shape does not open the other: they are told apart by the column, not by
// luck.
func TestShapesDoNotMix(t *testing.T) {
	k := keyring(t, master(t, "v1"))
	dk, version, _, _ := k.NewDataKey("c")
	sealed, _ := dk.Seal([]byte("x"), "c")
	value, _ := k.SealValue([]byte("x"), "c")
	if _, err := k.OpenValue(sealed, "c"); err == nil {
		t.Error("a record's secret opened as a value")
	}
	if _, err := dk.Open(value, "c"); err == nil {
		t.Error("a value opened as a record's secret")
	}
	if _, err := k.OpenDataKey(version, value, "c"); err == nil {
		t.Error("a value opened as a data key")
	}
}

// ---- Searching ----

func TestMAC(t *testing.T) {
	k := keyring(t, master(t, "v1"))
	mac := func(k *Keyring, ctx, v string) string {
		t.Helper()
		b, err := k.MAC(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	a := mac(k, "id_document/org1", "00112345678")
	if a != mac(k, "id_document/org1", "00112345678") {
		t.Error("the same value has two hashes")
	}
	if a == mac(k, "id_document/org2", "00112345678") || a == mac(k, "bank/org1", "00112345678") {
		t.Error("the context does not separate")
	}
	if a == mac(keyring(t, master(t, "v1")), "id_document/org1", "00112345678") {
		t.Error("the hash does not depend on the key")
	}
	without, err := New(Config{Keys: master(t, "v1")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := without.MAC("c", "v"); !errors.Is(err, ErrNoMACKey) {
		t.Errorf("without a key: %v", err)
	}
}

// ---- Configuration ----

func TestNew(t *testing.T) {
	good := master(t, "v1")
	_, key, _ := strings.Cut(good, ":")
	short := base64.StdEncoding.EncodeToString(make([]byte, 16))
	for name, c := range map[string]Config{
		"empty":            {},
		"only commas":      {Keys: " , "},
		"no version":       {Keys: key},
		"bad version":      {Keys: "V 1:" + key},
		"long version":     {Keys: strings.Repeat("a", 33) + ":" + key},
		"not base64":       {Keys: "v1:%%%"},
		"16 bytes":         {Keys: "v1:" + short},
		"repeated version": {Keys: good + "," + master(t, "v1")},
		"same key":         {Keys: good + ",v2:" + key},
		"MAC is a master":  {Keys: good, MACKey: key},
		"MAC not base64":   {Keys: good, MACKey: "no"},
	} {
		if _, err := New(c); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), key) {
			t.Errorf("%s: the error shows the key", name)
		}
	}
	k, err := New(Config{Keys: " " + good + " , " + master(t, "2026-12") + " "})
	if err != nil || k.Active() != "v1" {
		t.Fatalf("%v %v", k, err)
	}
	for _, bad := range []string{"", "Bad", "-v1", "_v1", strings.Repeat("a", 33)} {
		if _, err := NewMasterKey(bad); err == nil {
			t.Errorf("new version %q accepted", bad)
		}
	}
}
