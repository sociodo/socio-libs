package notify_test

import (
	"context"
	"fmt"

	"github.com/sociodo/socio-libs/notify"
)

// emails is a channel an application could add: it finds each person's address
// by itself, and whoever sends the message does not change.
type emails struct{ address map[string]string }

func (emails) Key() string { return "email" }

func (e emails) Send(_ context.Context, _ notify.DB, userIDs []string, m notify.Message) (notify.Result, error) {
	var r notify.Result
	for _, id := range userIDs {
		if to := e.address[id]; to != "" {
			fmt.Printf("to %s: %s\n", to, m.Title)
			r.Sent++
			r.Reached = append(r.Reached, id)
		}
	}
	return r, nil
}

func ExampleNotifier_Send() {
	n, err := notify.New(notify.Config{Channels: []notify.Channel{
		emails{address: map[string]string{"ana": "ana@example.com"}},
	}})
	if err != nil {
		panic(err)
	}
	var db notify.DB // pg.Pgx(pool) or pg.SQLDB(db)
	r, err := n.Send(context.Background(), db, []string{"ana", "ben"}, notify.Message{
		Title: "The water comes back at 3", URL: "/announcements/7",
	})
	fmt.Println(r.Reached, err)
	// Output:
	// to ana@example.com: The water comes back at 3
	// [ana] <nil>
}
