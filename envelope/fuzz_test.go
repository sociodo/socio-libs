package envelope

import (
	"strings"
	"testing"
)

// A blob from a database someone else could write to: it opens only if this
// keyring sealed it, and nothing makes it panic.
func FuzzOpenValue(f *testing.F) {
	master, _ := NewMasterKey("k1")
	k, err := New(Config{Keys: master})
	if err != nil {
		f.Fatal(err)
	}
	good, _ := k.SealValue([]byte("value"), "ctx")
	f.Add(good, "ctx")
	f.Add(good, "other")
	f.Add(good[:40], "ctx")
	f.Add([]byte{1, 32}, "")
	f.Add([]byte{1, 2, 'k', '1'}, "ctx")
	f.Fuzz(func(t *testing.T, blob []byte, ctx string) {
		plain, err := k.OpenValue(blob, ctx)
		if err == nil && (string(blob) != string(good) || ctx != "ctx" || string(plain) != "value") {
			t.Fatalf("opened %x in %q", blob, ctx)
		}
		if _, _, err := k.RewrapValue(blob, ctx); err == nil {
			if v, _ := ValueVersion(blob); v != "k1" {
				t.Fatalf("rewrapped a blob under %q", v)
			}
		}
		if _, err := k.OpenDataKey("k1", blob, ctx); err == nil {
			t.Fatalf("a data key out of %x", blob)
		}
	})
}

// Whatever is in the configuration, the error does not repeat it: it ends up
// in a log.
func FuzzNewNeverShowsTheKey(f *testing.F) {
	f.Add("v1:", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	f.Add("V 1:", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	f.Add("", "not a key at all, but long")
	f.Fuzz(func(t *testing.T, before, key string) {
		if len(key) < 20 || strings.Contains(before, key) {
			return
		}
		_, err := New(Config{Keys: before + key, MACKey: key})
		if err != nil && strings.Contains(err.Error(), key) {
			// A version is a name, not a secret, and may appear.
			if version, _, ok := strings.Cut(strings.TrimSpace(before+key), ":"); ok && strings.Contains(version, key) {
				return
			}
			t.Fatalf("the error shows the key: %v", err)
		}
	})
}
