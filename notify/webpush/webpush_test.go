package webpush_test

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sociodo/socio-libs/notify"
	"github.com/sociodo/socio-libs/notify/webpush"
)

var b64 = base64.RawURLEncoding

// browser is the other end: it has the keys a real one would create and
// decrypts as RFC 8291 says.
type browser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T) browser {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return browser{k, auth}
}

func (b browser) subscription(endpoint string) notify.Subscription {
	s := notify.Subscription{Endpoint: endpoint}
	s.Keys.P256dh, s.Keys.Auth = b64.EncodeToString(b.key.PublicKey().Bytes()), b64.EncodeToString(b.auth)
	return s
}

func (b browser) decrypt(t *testing.T, body []byte) string {
	t.Helper()
	salt, n := body[:16], int(body[20])
	serverKey, sealed := body[21:21+n], body[21+n:]
	pub, err := ecdh.P256().NewPublicKey(serverKey)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := b.key.ECDH(pub)
	if err != nil {
		t.Fatal(err)
	}
	derive := func(secret, salt []byte, info string, n int) []byte {
		out, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ikm := derive(secret, b.auth, "WebPush: info\x00"+string(b.key.PublicKey().Bytes())+string(serverKey), 32)
	block, _ := aes.NewCipher(derive(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, derive(ikm, salt, "Content-Encoding: nonce\x00", 12), sealed, nil)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(strings.TrimRight(string(plain), "\x00"), "\x02")
}

func TestDeliver(t *testing.T) {
	var body []byte
	var head http.Header
	status := 201
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		head = r.Header
		if status == 302 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	public, private, err := webpush.GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	deliver, dialed, err := webpush.NewTo(webpush.Config{PublicKey: public, PrivateKey: private,
		Subject: "https://app.example", Urgent: true, Hosts: []string{".example.com"}}, srv, "142.250.0.95")
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowser(t)
	to := func(endpoint string, payload []byte) notify.Delivery {
		return notify.Delivery{Subscription: b.subscription(endpoint), Payload: payload}
	}
	got, err := deliver(t.Context(), to("https://push.example.com/device", []byte(`{"title":"Hi"}`)))
	if err != nil || got != 201 {
		t.Fatalf("%d %v", got, err)
	}
	if len(*dialed) != 1 || (*dialed)[0] != "142.250.0.95:443" {
		t.Errorf("dialed %v", *dialed)
	}
	if plain := b.decrypt(t, body); plain != `{"title":"Hi"}` {
		t.Errorf("the browser reads %q", plain)
	}
	if head.Get("TTL") != "43200" || head.Get("Urgency") != "high" || !strings.HasPrefix(head.Get("Authorization"), "vapid t=") {
		t.Errorf("headers %v", head)
	}
	// The message's own urgency and time to live go before the defaults; a
	// fraction of a second is a whole one, never 0 ("now or never").
	for ttl, want := range map[time.Duration]string{90 * time.Minute: "5400", 1500 * time.Millisecond: "2", time.Millisecond: "1"} {
		d := to("https://push.example.com/device", nil)
		d.Urgency, d.TTL = notify.UrgencyVeryLow, ttl
		if got, err := deliver(t.Context(), d); err != nil || got != 201 {
			t.Fatalf("%d %v", got, err)
		}
		if head.Get("TTL") != want || head.Get("Urgency") != "very-low" {
			t.Errorf("%v: TTL %s, Urgency %s", ttl, head.Get("TTL"), head.Get("Urgency"))
		}
	}
	// Gone and redirects come back as they are.
	for _, status = range []int{410, 302} {
		if got, err := deliver(t.Context(), to("https://push.example.com/device", nil)); err != nil || got != status {
			t.Errorf("%d: %d %v", status, got, err)
		}
	}
	// Keys that cannot encrypt fail the same way every time: final.
	bad := to("https://push.example.com/device", nil)
	bad.Subscription.Keys.P256dh = "not-a-key"
	if _, err := deliver(t.Context(), bad); !errors.Is(err, notify.ErrPermanent) {
		t.Errorf("bad keys: %v", err)
	}
	// A failure does not say which device it was, and the network may come
	// back: it is not final.
	srv.CloseClientConnections()
	srv.Close()
	_, err = deliver(t.Context(), to("https://push.example.com/secret-device", nil))
	if err == nil || strings.Contains(err.Error(), "secret-device") || errors.Is(err, notify.ErrPermanent) {
		t.Errorf("error %v", err)
	}
}

func TestNew(t *testing.T) {
	public, private, _ := webpush.GenerateKeys()
	other, _, _ := webpush.GenerateKeys()
	for name, c := range map[string]webpush.Config{
		"empty":              {Subject: "https://app.example"},
		"not a pair":         {PublicKey: other, PrivateKey: private, Subject: "https://app.example"},
		"no private":         {PublicKey: public, Subject: "https://app.example"},
		"no subject":         {PublicKey: public, PrivateKey: private},
		"http":               {PublicKey: public, PrivateKey: private, Subject: "http://app.example"},
		"a host with a port": {PublicKey: public, PrivateKey: private, Subject: "https://app.example", Hosts: []string{"push.example.com:8443"}},
		"negative TTL":       {PublicKey: public, PrivateKey: private, Subject: "https://app.example", TTL: -1},
	} {
		if _, err := webpush.New(c); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), private) {
			t.Errorf("%s: the error shows the key", name)
		}
	}
	if _, err := webpush.New(webpush.Config{PublicKey: public + "=", PrivateKey: private, Subject: "ops@app.example"}); err != nil {
		t.Errorf("an email address: %v", err)
	}
}
