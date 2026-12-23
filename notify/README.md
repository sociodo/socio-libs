# notify

What needs attention, told to whoever has to act: a bell with the open notices
inside the application, and a message to the person's phone even when it is
closed.

```
go get github.com/sociodo/socio-libs/notify
```

The tables it needs are in the [package documentation](notify.go); the
application puts them in its own migrations.

## Notices: say what is true

The application does not open and close notices. It says what is true now, and
`Sync` works out the rest:

```go
opened, err := notify.Sync(ctx, pg.Pgx(tx), shopID, []notify.Notice{
    {Key: "stock_out:" + id, Audience: "inventory.receive", Level: notify.Bad,
        Title: "Ran out: USB-C cable", URL: "/inventory/" + id},
})
```

When the cable is back in stock it is no longer in the list, and the notice
closes on its own. If it runs out again, it is a new notice.

`OpenFor`, `ClosedFor`, `Unseen` and `MarkSeen` feed the bell; `Bell`, `List`
and `PushSettings` draw it (templ), with the words in `Phrases`.

## Messages: one call, any channel

```go
push, err := notify.WebPush(notify.WebPushConfig{Deliver: deliver, Icon: "/icon-192.png"})
n, err := notify.New(notify.Config{Channels: []notify.Channel{push}})

r, err := n.Send(ctx, pg.Pgx(pool), userIDs, notify.Message{
    Title: "The water comes back at 3", URL: "/announcements/7"})
// r.Reached: who got it; r.Sent: on how many devices
```

A `Channel` is given user IDs and finds each address by itself, so email or
WhatsApp are another channel in the configuration and `Send` does not change.

`r.Failed` are the people who have an address and were not reached (every
delivery failed, the message expired on the way, or the context ended): the
ones to try again later. Whoever is in neither list has nowhere to get it.

### Urgency and expiry

```go
notify.Message{Title: "The water comes back at 3", URL: "/announcements/7",
    Urgency: notify.UrgencyHigh, Expires: threeOClock}
```

`Urgency` (`very-low`, `low`, `normal`, `high`) tells the push service whether
to wake a phone that is saving battery; empty leaves it to the channel.
`Expires` is when the message stops saying anything true: nothing is sent
after it (`ErrExpired`), and a push service keeps it for a phone that is off
only until then. Neither travels inside the message.

### Many people at once

A message to hundreds of people goes out `Parallel` deliveries at a time (16
by default), and the context stops it: what had not started is not sent.

A delivery that failed for a reason that may pass (the push service answered
408, 429 or 5xx, or the network failed) is tried again after `Retry.Wait`,
then twice as long, up to `Retry.MaxWait`, each wait a random amount between
half and all of it so that hundreds of retries do not arrive together; never
past `Expires`. By default, 3 attempts with waits of 1 s doubling up to 30 s.
A device that is gone (404, 410), any other answer, or an error marked with
`notify.Permanent` is not tried again.

```go
push, err := notify.WebPush(notify.WebPushConfig{Deliver: deliver, Parallel: 20,
    Retry: notify.Retry{Attempts: 4, Wait: 2 * time.Second, MaxWait: 10 * time.Second}})
```

The same failure on many devices comes back once in the error, with how many
times.

A notice goes to a phone once: `ClaimUnpushed` hands each one to a single
process. When to do it (not at night, several in one message) is the
application's decision.

## Web Push

The browser subscribes (`notify.js` does it, with the VAPID public key), the
application stores the device with `Subscribe`, and a device the push service
says is gone (404, 410) is deleted on the next send.

This package does not reach the network: `Deliver` is the function that
encrypts, signs with the VAPID keys and posts (`notify/webpush` is one), given
a `Delivery` with the message's urgency and time to live. The address it posts to came
from a browser, so give it an HTTP client with a time limit and, if the server
can see private services, one that refuses private addresses.
