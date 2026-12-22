package envelope

import (
	"crypto/cipher"
	"crypto/rand"
	"fmt"
)

// DataKey is a record's data key, already open. It only lives in memory.
type DataKey struct {
	aead cipher.AEAD
}

// NewDataKey creates a record's data key and wraps it with the active master.
// It returns the open key (to seal with) and what is stored: the version and
// the wrapped key.
func (k *Keyring) NewDataKey(context string) (*DataKey, string, []byte, error) {
	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", nil, err
	}
	defer clear(raw)
	dk, err := newAEAD(raw)
	if err != nil {
		return nil, "", nil, err
	}
	wrapped, err := seal(k.keys[k.active], raw, context)
	if err != nil {
		return nil, "", nil, err
	}
	return &DataKey{aead: dk}, k.active, wrapped, nil
}

// OpenDataKey unwraps a stored data key with the version stored beside it.
func (k *Keyring) OpenDataKey(version string, wrapped []byte, context string) (*DataKey, error) {
	raw, err := k.unwrap(version, wrapped, context)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	dk, err := newAEAD(raw)
	if err != nil {
		return nil, err
	}
	return &DataKey{aead: dk}, nil
}

// Rewrap wraps a data key again with the active master. What was sealed with
// it does not change: that is what makes rotating cheap.
func (k *Keyring) Rewrap(version string, wrapped []byte, context string) (string, []byte, error) {
	raw, err := k.unwrap(version, wrapped, context)
	if err != nil {
		return "", nil, err
	}
	defer clear(raw)
	out, err := seal(k.keys[k.active], raw, context)
	if err != nil {
		return "", nil, err
	}
	return k.active, out, nil
}

func (k *Keyring) unwrap(version string, wrapped []byte, context string) ([]byte, error) {
	master, ok := k.keys[version]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownVersion, version)
	}
	raw, err := open(master, wrapped, context)
	if err != nil {
		return nil, err
	}
	if len(raw) != keySize {
		clear(raw)
		return nil, ErrOpen
	}
	return raw, nil
}

// Seal encrypts one of the record's secrets with its data key.
func (d *DataKey) Seal(plain []byte, context string) ([]byte, error) {
	return seal(d.aead, plain, context)
}

// Open decrypts what Seal returned.
func (d *DataKey) Open(sealed []byte, context string) ([]byte, error) {
	return open(d.aead, sealed, context)
}

func seal(aead cipher.AEAD, plain []byte, context string) ([]byte, error) {
	out := make([]byte, 1+nonceSize, minSealLen+len(plain))
	out[0] = formatV1
	if _, err := rand.Read(out[1:]); err != nil {
		return nil, err
	}
	return aead.Seal(out, out[1:1+nonceSize], plain, []byte(context)), nil
}

func open(aead cipher.AEAD, sealed []byte, context string) ([]byte, error) {
	if len(sealed) < minSealLen || sealed[0] != formatV1 {
		return nil, ErrOpen
	}
	plain, err := aead.Open(nil, sealed[1:1+nonceSize], sealed[1+nonceSize:], []byte(context))
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}
