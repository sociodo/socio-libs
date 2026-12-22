# comms

Links that start a conversation with a person: WhatsApp, a call, an SMS, an
email, Instagram.

```
go get github.com/sociodo/socio-libs/comms
```

It sends nothing. It builds the link (`wa.me`, `tel:`, `sms:`, `mailto:`,
`ig.me`) with the destination and the text, and the person presses send on
their own phone: no provider, no account, no cost, and the message leaves
from a number the customer already knows.

```go
phones := comms.DR // or your own comms.Phones
who := comms.Contact{Name: "María", Phone: "809-555-1234", Email: "maria@example.com"}
msg := comms.Message{Text: "Your phone is ready.", Subject: "Repair #1042"}

for _, a := range comms.Actions(who, msg,
    comms.WhatsApp{Phones: phones},
    comms.Call{Phones: phones, Name: "Llamar"}, // the label, in your language
    comms.SMS{Phones: phones},
    comms.Email{},
) {
    // a.Key ("whatsapp"), a.Label ("WhatsApp"), a.Link ("https://wa.me/…")
}
```

- A channel that cannot reach the person with what is known (no phone, no
  email) gives no button. WhatsApp with a text but no phone still does: it
  opens WhatsApp to pick the recipient.
- Labels are English by default (`WhatsApp`, `Call`, `SMS`, `Email`,
  `Instagram`); each channel takes a `Name`.
- A new channel is another implementation of `Channel`; the screens ask for
  links by channel and do not change.

## Phones

`Phones` holds a country's rules: calling code, local length, own area codes.
`Clean` is the form to store (the same number never stored two ways),
`Display` the form to read, `International` the form links need. `comms.DR`
is the Dominican Republic.

| Typed | `International` |
|---|---|
| `809-555-0101` (own area code) | `18095550101` |
| `+1 809 555 0101`, `1-809-555-0101`, `001 809…` | `18095550101`, not twice |
| `+34 612 345 678` (foreign) | as it comes |
| letters, an extension, too short or too long | `""`: no link |

A foreign number without its calling code stays as it comes too: only the
country's own area codes tell that the code is missing. `Clean` keeps digits
only, so an extension is lost once stored: check `International` on what the
person typed if the application wants to say the number is wrong.

## What it refuses

Whatever the person typed goes into a link someone will tap, so:

- an email address that would reshape the `mailto:` link (a `?`, `&`, `#`,
  `%`, a comma or semicolon, spaces or control characters) gives no button: it
  could add recipients, headers or a body;
- an Instagram handle with `/`, `?`, `#` or a space gives no button;
- texts are percent-encoded, with spaces as `%20` (some apps show `+`
  literally).
