package notify_test

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sociodo/socio-libs/notify"
)

// emails is a channel an application could add: it finds each person's address
// by itself, and whoever sends the message does not change.
type emails struct{ address map[string]string }

func (emails) Key() string { return "email" }

func (e emails) Send(_ context.Context, _ notify.DB, userIDs []string, m notify.Message) (notify.Result, error) {
	var r notify.Result
	for _, id := range userIDs {
		switch to := e.address[id]; {
		case strings.HasSuffix(to, ".invalid"):
			// The mail server refused it: someone to try again later.
			r.Failed = append(r.Failed, id)
		case to != "":
			fmt.Printf("to %s: %s\n", to, m.Title)
			r.Sent++
			r.Reached = append(r.Reached, id)
		}
	}
	return r, nil
}

func ExampleNotifier_Send() {
	n, err := notify.New(notify.Config{Channels: []notify.Channel{
		emails{address: map[string]string{"ana": "ana@example.com", "eva": "eva@mail.invalid"}},
	}})
	if err != nil {
		panic(err)
	}
	var db notify.DB // pg.Pgx(pool) or pg.SQLDB(db)
	r, err := n.Send(context.Background(), db, []string{"ana", "ben", "eva"}, notify.Message{
		Title: "The water comes back at 3", URL: "/announcements/7",
		// It says nothing after 3, and it is worth waking the phone for.
		Expires: time.Now().Add(2 * time.Hour), Urgency: notify.UrgencyHigh,
	})
	fmt.Println("reached", r.Reached, "failed", r.Failed, err)
	// Output:
	// to ana@example.com: The water comes back at 3
	// reached [ana] failed [eva] <nil>
}

func ExampleWebPush() {
	push, err := notify.WebPush(notify.WebPushConfig{
		Deliver: func(context.Context, notify.Delivery) (int, error) {
			return 201, nil // webpush.New does it for real
		},
		Icon: "/icon-192.png",
		// Twenty phones at a time, for a message to hundreds of people.
		Parallel: 20,
		// A push service that is busy gets it again after about 2, 4 and 8
		// seconds; one that says the device is gone does not.
		Retry: notify.Retry{Attempts: 4, Wait: 2 * time.Second, MaxWait: 10 * time.Second},
	})
	if err != nil {
		panic(err)
	}
	n, err := notify.New(notify.Config{Channels: []notify.Channel{push}})
	fmt.Println(n.Enabled(), err)
	// Output: true <nil>
}
