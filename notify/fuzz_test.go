package notify

import (
	"encoding/json"
	"net/url"
	"testing"
)

// What the browser sends as a subscription is an address the server will make
// requests to: only a plain https one gets in.
func FuzzSubscription(f *testing.F) {
	for _, s := range []string{
		`{"endpoint":"https://push.example/a","keys":{"p256dh":"BPk3","auth":"q8w"}}`,
		`{"endpoint":"http://push.example/a","keys":{"p256dh":"BPk3","auth":"q8w"}}`,
		`{"endpoint":"https://user@push.example/","keys":{"p256dh":"BPk3","auth":"q8w"}}`,
		`{"endpoint":"https://","keys":{"p256dh":"x","auth":"y"}}`, `{}`, `null`, `[]`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		var s Subscription
		if json.Unmarshal(body, &s) != nil || s.check() != nil {
			return
		}
		u, err := url.Parse(s.Endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s.Endpoint) > 2000 {
			t.Fatalf("accepted %q", s.Endpoint)
		}
	})
}
