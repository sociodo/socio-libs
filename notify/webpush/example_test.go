package webpush_test

import (
	"fmt"

	"github.com/sociodo/socio-libs/notify"
	"github.com/sociodo/socio-libs/notify/webpush"
)

func ExampleNew() {
	public, private, _ := webpush.GenerateKeys() // once; they go in the configuration
	deliver, err := webpush.New(webpush.Config{
		PublicKey: public, PrivateKey: private, Subject: "https://app.example",
	})
	if err != nil {
		panic(err)
	}
	push, err := notify.WebPush(notify.WebPushConfig{Deliver: deliver})
	if err != nil {
		panic(err)
	}
	n, err := notify.New(notify.Config{Channels: []notify.Channel{push}})
	fmt.Println(n.Enabled(), err)
	// Output: true <nil>
}
