// Package envelope encrypts what a database must not hold in the clear:
// certificates, bank accounts, identity documents. Every record or value has
// its own data key (AES-256-GCM), and that key is stored wrapped (encrypted)
// with a master key that is never in the database.
//
// Why an envelope and not the master key directly: rotating the master is
// wrapping 32 bytes again per record, without decrypting the data; and the
// master only ever encrypts random keys, never data, so it can live elsewhere
// (a file, a KMS later) without changing what is stored.
//
// # Keys
//
// Master keys come from the application's configuration, each with a version:
// "v2:BASE64,v1:BASE64". The first one is active (it wraps what is new); the
// others only unwrap what they wrapped. The version is stored next to the
// wrapped key, so the right one is used without trying them all. To rotate:
// put the new key first, rewrap everything, remove the old one.
//
// # Two shapes
//
// There are two ways to store it, because two applications already had data in
// each. They are different formats and one does not open the other: pick one
// per column and keep it.
//
// A record with several secrets (a certificate and its password) has one data
// key, in columns of its own: [Keyring.NewDataKey], [Keyring.OpenDataKey],
// [Keyring.Rewrap], and [DataKey.Seal] and [DataKey.Open] for each secret.
//
//	wrapped key:   0x01 | nonce (12) | AES-256-GCM(master, data key, context)
//	sealed secret: 0x01 | nonce (12) | AES-256-GCM(data key, secret, context)
//
// A single value (a bank account) goes in one column that carries everything:
// [Keyring.SealValue], [Keyring.OpenValue], [Keyring.RewrapValue].
//
//	0x01 | n | version (n bytes) | nonce (12) | wrapped data key (48) |
//	nonce (12) | encrypted value
//
// where the key is wrapped with the header (0x01 | n | version) and the
// context as associated data, and the value is sealed with 0x01 and the
// context. The version is left out of the value's associated data on purpose:
// that is what lets a rewrap leave the value untouched.
//
// # Context
//
// The context ties each piece to its place: the record it belongs to and what
// it is ("issuer/7/password"). A blob copied to another row or another column
// does not open. It is not secret and it is not stored: the application builds
// it again when it reads. It can never change once there is data.
//
// # Searching
//
// Encrypted values cannot be searched or be unique. [Keyring.MAC] gives a keyed
// hash to store beside them: equal values have equal hashes, and without the
// key nobody can try candidates against a stolen copy of the database.
package envelope

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	formatV1   = 1
	keySize    = 32
	nonceSize  = 12
	tagSize    = 16
	maxVersion = 32
	minSealLen = 1 + nonceSize + tagSize
)

// ErrOpen means it could not be opened: another key, another record, altered
// or corrupt. It does not say which on purpose: that would be an oracle for
// whoever tries blobs.
var ErrOpen = errors.New("envelope: could not decrypt")

// ErrUnknownVersion means the master key it was wrapped with is no longer in
// the configuration.
var ErrUnknownVersion = errors.New("envelope: the master key of that version is not configured")

// ErrNoMACKey means the keyring was built without Config.MACKey.
var ErrNoMACKey = errors.New("envelope: no key for searches is configured")

// Versions are lowercase letters, digits, "-" and "_". New ones start with a
// letter or a digit; what is configured is only required to fit the alphabet,
// because there is data already wrapped under such names.
var (
	versionRe    = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	newVersionRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Config are the keys. They are secrets: the application reads them from its
// environment or a file, never from the database.
type Config struct {
	// Keys are the master keys, "version:base64" separated by commas, 32
	// bytes each. The first is the active one.
	Keys string
	// MACKey is the key of the hashes for searching, base64 of 32 bytes. It
	// must not be one of the master keys. Leave it empty if MAC is not used.
	// It cannot be rotated without computing every stored hash again.
	MACKey string
}

// Keyring holds the configured keys. It is safe for concurrent use.
type Keyring struct {
	active string
	keys   map[string]cipher.AEAD
	order  []string
	mac    []byte
}

// New builds the keyring. No error it returns contains a key.
func New(cfg Config) (*Keyring, error) {
	k := &Keyring{keys: map[string]cipher.AEAD{}}
	seen := map[[32]byte]string{}
	for i, entry := range strings.Split(cfg.Keys, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		version, b64, ok := strings.Cut(entry, ":")
		if !ok || !versionRe.MatchString(version) {
			return nil, fmt.Errorf("envelope: master key %d must be \"version:base64\", the version in lowercase letters, digits, - or _ (up to %d)", i+1, maxVersion)
		}
		key, err := decodeKey(b64)
		if err != nil {
			return nil, fmt.Errorf("envelope: master key %q %w", version, err)
		}
		if _, dup := k.keys[version]; dup {
			return nil, fmt.Errorf("envelope: version %q is there twice", version)
		}
		sum := sha256.Sum256(key)
		if other, dup := seen[sum]; dup {
			return nil, fmt.Errorf("envelope: master keys %q and %q are the same key", other, version)
		}
		seen[sum] = version
		aead, err := newAEAD(key)
		if err != nil {
			return nil, err
		}
		k.keys[version] = aead
		k.order = append(k.order, version)
	}
	if len(k.order) == 0 {
		return nil, errors.New("envelope: there is no master key")
	}
	k.active = k.order[0]
	if cfg.MACKey != "" {
		mac, err := decodeKey(cfg.MACKey)
		if err != nil {
			return nil, fmt.Errorf("envelope: the key for searches %w", err)
		}
		if other, dup := seen[sha256.Sum256(mac)]; dup {
			return nil, fmt.Errorf("envelope: the key for searches cannot be master key %q", other)
		}
		k.mac = mac
	}
	return k, nil
}

func decodeKey(s string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("is not base64 of %d bytes", keySize)
	}
	return key, nil
}

// NewMasterKey returns a new master key as Config.Keys takes it.
func NewMasterKey(version string) (string, error) {
	if !newVersionRe.MatchString(version) {
		return "", fmt.Errorf("envelope: version %q: lowercase letters, digits, - or _ (up to %d), starting with a letter or a digit", version, maxVersion)
	}
	key, err := NewMACKey()
	if err != nil {
		return "", err
	}
	return version + ":" + key, nil
}

// NewMACKey returns a new key as Config.MACKey takes it.
func NewMACKey() (string, error) {
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(key), nil
}

// Active is the version that wraps what is new.
func (k *Keyring) Active() string { return k.active }

// Versions are the configured versions, the active one first.
func (k *Keyring) Versions() []string { return append([]string(nil), k.order...) }

// MAC is the hash to search an encrypted value by: HMAC-SHA256 of the context,
// a zero byte and the value. Normalize the value first (case, hyphens,
// spaces), always the same way.
//
// The context separates what must not be comparable: put in it what the value
// is and whose it is ("id_document", the organization), so a stolen copy of
// the database does not tell that two customers share a person.
func (k *Keyring) MAC(context, value string) ([]byte, error) {
	if k.mac == nil {
		return nil, ErrNoMACKey
	}
	m := hmac.New(sha256.New, k.mac)
	m.Write([]byte(context))
	m.Write([]byte{0})
	m.Write([]byte(value))
	return m.Sum(nil), nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
