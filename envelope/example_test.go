package envelope_test

import (
	"fmt"

	"github.com/sociodo/socio-libs/envelope"
)

// A record with two secrets: one data key, three columns.
func ExampleKeyring_NewDataKey() {
	master, _ := envelope.NewMasterKey("v1") // once; it goes in the environment
	keys, err := envelope.New(envelope.Config{Keys: master})
	if err != nil {
		panic(err)
	}

	dk, version, wrapped, _ := keys.NewDataKey("issuer/7/key")
	p12, _ := dk.Seal([]byte("the certificate"), "issuer/7/p12")
	// Store version, wrapped and p12. To read:
	dk, _ = keys.OpenDataKey(version, wrapped, "issuer/7/key")
	plain, _ := dk.Open(p12, "issuer/7/p12")
	fmt.Println(version, string(plain))
	// Output: v1 the certificate
}

// A single value in one column, with a hash beside it to search by.
func ExampleKeyring_SealValue() {
	master, _ := envelope.NewMasterKey("v1")
	mac, _ := envelope.NewMACKey()
	keys, err := envelope.New(envelope.Config{Keys: master, MACKey: mac})
	if err != nil {
		panic(err)
	}

	blob, _ := keys.SealValue([]byte("001-1234567-8"), "guests/id_number/42")
	hash, _ := keys.MAC("id_document/organization-3", "00112345678")
	fmt.Println(len(hash), "bytes to search by")

	plain, _ := keys.OpenValue(blob, "guests/id_number/42")
	fmt.Println(string(plain))
	_, err = keys.OpenValue(blob, "guests/id_number/43") // another row
	fmt.Println(err)
	// Output:
	// 32 bytes to search by
	// 001-1234567-8
	// envelope: could not decrypt
}
