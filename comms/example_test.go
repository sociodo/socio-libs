package comms_test

import (
	"fmt"

	"github.com/sociodo/socio-libs/comms"
)

func ExamplePhones_International() {
	for _, typed := range []string{"809-555-0101", "+1 (809) 555-0101", "+34 612 345 678", "809-555-0101 ext 2"} {
		fmt.Printf("%q\n", comms.DR.International(typed))
	}
	// Output:
	// "18095550101"
	// "18095550101"
	// "34612345678"
	// ""
}

func ExampleActions() {
	who := comms.Contact{Name: "María", Phone: "809-555-1234"}
	msg := comms.Message{Text: "Your phone is ready."}
	for _, a := range comms.Actions(who, msg, comms.WhatsApp{Phones: comms.DR}, comms.Call{Phones: comms.DR}, comms.Email{}) {
		fmt.Println(a.Label, a.Link)
	}
	// Output:
	// WhatsApp https://wa.me/18095551234?text=Your%20phone%20is%20ready.
	// Call tel:+18095551234
}
