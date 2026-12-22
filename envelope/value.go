package envelope

import (
	"crypto/rand"
	"errors"
	"fmt"
)

// SealValue encrypts a value with a data key of its own, wrapped with the
// active master. The blob carries all that is needed to open it, except the
// master key and the context.
func (k *Keyring) SealValue(plain []byte, context string) ([]byte, error) {
	if context == "" {
		return nil, errors.New("envelope: a value needs a context")
	}
	dek := make([]byte, keySize)
	if _, err := rand.Read(dek); err != nil {
		return nil, err
	}
	defer clear(dek)
	data, err := newAEAD(dek)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 2+len(k.active)+2*nonceSize+keySize+2*tagSize+len(plain))
	if out, err = k.wrapInto(out, dek, context); err != nil {
		return nil, err
	}
	var nonce [nonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	out = append(out, nonce[:]...)
	return data.Seal(out, nonce[:], plain, valueAAD(context)), nil
}

// OpenValue decrypts what SealValue returned.
func (k *Keyring) OpenValue(blob []byte, context string) ([]byte, error) {
	p, err := parseValue(blob)
	if err != nil {
		return nil, err
	}
	dek, err := k.unwrapValue(p, context)
	if err != nil {
		return nil, err
	}
	defer clear(dek)
	return openData(dek, p, context)
}

// RewrapValue returns the same value with its data key wrapped by the active
// master; the encrypted value does not change. If it already was, it returns
// the same blob and false. It first checks that the value opens in this
// context: a blob outside its row is not rewrapped.
func (k *Keyring) RewrapValue(blob []byte, context string) ([]byte, bool, error) {
	p, err := parseValue(blob)
	if err != nil {
		return nil, false, err
	}
	if p.version == k.active {
		return blob, false, nil
	}
	dek, err := k.unwrapValue(p, context)
	if err != nil {
		return nil, false, err
	}
	defer clear(dek)
	plain, err := openData(dek, p, context)
	if err != nil {
		return nil, false, err
	}
	clear(plain)
	out, err := k.wrapInto(make([]byte, 0, len(blob)+maxVersion), dek, context)
	if err != nil {
		return nil, false, err
	}
	out = append(out, p.dataNonce...)
	return append(out, p.data...), true, nil
}

// ValueVersion says which master key a blob is wrapped with, without opening
// it.
func ValueVersion(blob []byte) (string, error) {
	p, err := parseValue(blob)
	if err != nil {
		return "", err
	}
	return p.version, nil
}

// wrapInto appends the header and the data key wrapped by the active master.
func (k *Keyring) wrapInto(out, dek []byte, context string) ([]byte, error) {
	header := append([]byte{formatV1, byte(len(k.active))}, k.active...) //nolint:gosec // New refuses versions over 32 bytes
	var nonce [nonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	out = append(append(out, header...), nonce[:]...)
	return k.keys[k.active].Seal(out, nonce[:], dek, wrapAAD(header, context)), nil
}

func (k *Keyring) unwrapValue(p parsedValue, context string) ([]byte, error) {
	master, ok := k.keys[p.version]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownVersion, p.version)
	}
	dek, err := master.Open(nil, p.wrapNonce, p.wrapped, wrapAAD(p.header, context))
	if err != nil || len(dek) != keySize {
		return nil, ErrOpen
	}
	return dek, nil
}

func openData(dek []byte, p parsedValue, context string) ([]byte, error) {
	aead, err := newAEAD(dek)
	if err != nil {
		return nil, ErrOpen
	}
	plain, err := aead.Open(nil, p.dataNonce, p.data, valueAAD(context))
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}

func wrapAAD(header []byte, context string) []byte {
	return append(append([]byte(nil), header...), context...)
}

func valueAAD(context string) []byte { return append([]byte{formatV1}, context...) }

type parsedValue struct {
	header, wrapNonce, wrapped, dataNonce, data []byte
	version                                     string
}

func parseValue(blob []byte) (parsedValue, error) {
	var p parsedValue
	if len(blob) < 2 || blob[0] != formatV1 {
		return p, ErrOpen
	}
	n := int(blob[1])
	if n == 0 || n > maxVersion || len(blob) < 2+n+nonceSize+keySize+tagSize+nonceSize+tagSize {
		return p, ErrOpen
	}
	p.header, p.version = blob[:2+n], string(blob[2:2+n])
	if !versionRe.MatchString(p.version) {
		return parsedValue{}, ErrOpen
	}
	rest := blob[2+n:]
	p.wrapNonce, rest = rest[:nonceSize], rest[nonceSize:]
	p.wrapped, rest = rest[:keySize+tagSize], rest[keySize+tagSize:]
	p.dataNonce, p.data = rest[:nonceSize], rest[nonceSize:]
	return p, nil
}
