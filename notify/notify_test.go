package notify_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/sociodo/socio-libs/notify"
	"github.com/sociodo/socio-libs/pg"
)

// ddl is the one in the package documentation: TestDocumentedDDL checks it.
func ddl(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile("notify.go")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, line := range strings.Split(string(src), "\n") {
		if l, ok := strings.CutPrefix(line, "//\t"); ok {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func hexID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func uuid() string {
	h := hexID(16)
	return h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-8" + h[17:20] + "-" + h[20:]
}

// open gives a pool on a schema of its own, with the documented tables.
func open(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("SOCIOLIBS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("SOCIOLIBS_TEST_DATABASE_URL is not set: this test needs a real PostgreSQL")
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	schema := "t_" + hexID(6)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})
	if _, err := pool.Exec(t.Context(), "CREATE SCHEMA "+schema+"; "+ddl(t)); err != nil {
		t.Fatal(err)
	}
	return pool
}

// onBoth runs the test with each driver the contract admits.
func onBoth(t *testing.T, test func(t *testing.T, db notify.DB)) {
	t.Run("pgx", func(t *testing.T) { test(t, pg.Pgx(open(t))) })
	t.Run("database/sql", func(t *testing.T) {
		db := stdlib.OpenDBFromPool(open(t))
		t.Cleanup(func() { _ = db.Close() })
		test(t, pg.SQLDB(db))
	})
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func keys(ns []notify.Notice) string {
	var out []string
	for _, n := range ns {
		out = append(out, n.Key)
	}
	return strings.Join(out, ",")
}

// A notice opens when its condition starts, is updated while it lasts, closes
// on its own, and if it comes back it is a new one.
func TestNoticesOpenAndClose(t *testing.T) {
	onBoth(t, func(t *testing.T, db notify.DB) {
		ctx, shop, other, ana := t.Context(), uuid(), uuid(), uuid()
		list := must[[]notify.Notice](t)

		low := notify.Notice{Key: "low:1", Audience: "buy", Level: notify.Warn, Title: "Running out", Body: "2 left", URL: "/p/1"}
		out := notify.Notice{Key: "out:2", Audience: "buy", Level: notify.Bad, Title: "Ran out"}
		all := notify.Notice{Key: "call", Title: "Call 3 people"}
		opened := list(notify.Sync(ctx, db, shop, []notify.Notice{low, out, all, {Key: "call", Title: "repeated"}, {Title: "no key"}}))
		if keys(opened) != "low:1,out:2,call" || opened[0].ID == "" || opened[0].OpenedAt.IsZero() {
			t.Fatalf("opened %+v", opened)
		}
		// The most urgent first; the audience decides; another scope, nothing.
		if got := keys(list(notify.OpenFor(ctx, db, shop, ana, []string{"buy"}, 0))); got != "out:2,low:1,call" {
			t.Errorf("open: %s", got)
		}
		if got := keys(list(notify.OpenFor(ctx, db, shop, ana, []string{"buy"}, 1))); got != "out:2" {
			t.Errorf("limit: %s", got)
		}
		if got := keys(list(notify.OpenFor(ctx, db, shop, ana, nil, 0))); got != "call" {
			t.Errorf("without the audience: %s", got)
		}
		if got := list(notify.OpenFor(ctx, db, other, ana, []string{"buy"}, 0)); len(got) != 0 {
			t.Errorf("another scope: %+v", got)
		}

		// Seen, and then something new.
		count := must[int](t)
		if n := count(notify.Unseen(ctx, db, shop, ana, []string{"buy"})); n != 3 {
			t.Errorf("unseen: %d", n)
		}
		if err := notify.MarkSeen(ctx, db, shop, ana); err != nil {
			t.Fatal(err)
		}
		if n := count(notify.Unseen(ctx, db, shop, ana, []string{"buy"})); n != 0 {
			t.Errorf("after seeing them: %d", n)
		}

		// One changes its text, one is gone, the rest stay.
		low.Body = "1 left"
		if opened := list(notify.Sync(ctx, db, shop, []notify.Notice{low, all})); len(opened) != 0 {
			t.Errorf("opened again: %+v", opened)
		}
		got := list(notify.OpenFor(ctx, db, shop, ana, []string{"buy"}, 0))
		if keys(got) != "low:1,call" || got[0].Body != "1 left" || got[0].Unseen || !got[0].Open() {
			t.Errorf("after the change: %+v", got)
		}
		closed := list(notify.ClosedFor(ctx, db, shop, ana, []string{"buy"}, time.Now().Add(-time.Hour), 10))
		if keys(closed) != "out:2" || closed[0].Open() {
			t.Errorf("closed: %+v", closed)
		}

		// It comes back: another notice, and unseen.
		again := list(notify.Sync(ctx, db, shop, []notify.Notice{low, all, out}))
		if keys(again) != "out:2" || again[0].ID == closed[0].ID {
			t.Errorf("it came back: %+v", again)
		}
		if n := count(notify.Unseen(ctx, db, shop, ana, []string{"buy"})); n != 1 {
			t.Errorf("unseen after it came back: %d", n)
		}

		// One by one.
		one, err := notify.Get(ctx, db, shop, ana, again[0].ID)
		if err != nil || one.Key != "out:2" {
			t.Errorf("get: %+v %v", one, err)
		}
		if _, err := notify.Get(ctx, db, other, ana, again[0].ID); !errors.Is(err, notify.ErrNotFound) {
			t.Errorf("from another scope: %v", err)
		}
		if s, err := notify.ScopeOf(ctx, db, again[0].ID); err != nil || s != shop {
			t.Errorf("scope: %q %v", s, err)
		}
		if _, err := notify.ScopeOf(ctx, db, "not-an-id"); !errors.Is(err, notify.ErrNotFound) {
			t.Errorf("no such notice: %v", err)
		}

		// Claimed once.
		if got := list(notify.ClaimUnpushed(ctx, db, shop)); len(got) != 3 {
			t.Errorf("claimed: %s", keys(got))
		}
		if got := list(notify.ClaimUnpushed(ctx, db, shop)); len(got) != 0 {
			t.Errorf("claimed twice: %s", keys(got))
		}
	})
}

func sub(endpoint string) notify.Subscription {
	s := notify.Subscription{Endpoint: endpoint}
	s.Keys.P256dh, s.Keys.Auth = "BPk3", "q8w"
	return s
}

// Devices: they follow whoever signed in, the dead ones are deleted, and one
// that fails does not stop the rest.
func TestWebPush(t *testing.T) {
	onBoth(t, func(t *testing.T, db notify.DB) {
		ctx, ana, ben, eva := t.Context(), uuid(), uuid(), uuid()
		add := func(user, endpoint string) {
			t.Helper()
			if err := notify.Subscribe(ctx, db, user, sub(endpoint), "Agent \xff"+strings.Repeat("é", 400)); err != nil {
				t.Fatal(err)
			}
		}
		add(ana, "https://push.example/ana-phone")
		add(ana, "https://push.example/ana-laptop")
		add(ben, "https://push.example/broken")
		add(ben, "https://push.example/gone")

		got := map[string]notify.Message{}
		broken := 0
		ch, err := notify.WebPush(notify.WebPushConfig{Icon: "/icon.png", Parallel: 1,
			Retry: notify.Retry{Attempts: 2, Wait: time.Millisecond, MaxWait: time.Millisecond},
			Deliver: func(_ context.Context, d notify.Delivery) (int, error) {
				switch s := d.Subscription; {
				case strings.HasSuffix(s.Endpoint, "/gone"):
					return 410, nil
				case strings.HasSuffix(s.Endpoint, "/broken"):
					broken++
					return 500, nil
				}
				var m notify.Message
				if err := json.Unmarshal(d.Payload, &m); err != nil {
					t.Error(err)
				}
				got[d.Subscription.Endpoint] = m
				return 201, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		n, err := notify.New(notify.Config{Channels: []notify.Channel{ch}})
		if err != nil {
			t.Fatal(err)
		}
		r, err := n.Send(ctx, db, []string{ben, strings.ToUpper(ana), eva}, notify.Message{Title: "Hi", URL: "/x"})
		if r.Sent != 2 || !slices.Equal(r.Reached, []string{strings.ToUpper(ana)}) || !slices.Equal(r.Failed, []string{ben}) {
			t.Errorf("result %+v", r)
		}
		if broken != 2 {
			t.Errorf("the push service failing was tried %d times", broken)
		}
		if err == nil || !strings.Contains(err.Error(), "webpush") || !strings.Contains(err.Error(), "500") {
			t.Errorf("the failure is not reported: %v", err)
		}
		if m := got["https://push.example/ana-phone"]; m.Title != "Hi" || m.Icon != "/icon.png" {
			t.Errorf("message %+v", m)
		}
		if c, err := notify.Devices(ctx, db, ben); err != nil || c != 1 {
			t.Errorf("the dead device is still there: %d %v", c, err)
		}

		// Someone else signs in on the phone: it is theirs now.
		add(eva, "https://push.example/ana-phone")
		if r, err := n.Send(ctx, db, []string{ana, eva}, notify.Message{Title: "Hi"}); err != nil || r.Sent != 2 || len(r.Reached) != 2 {
			t.Errorf("%+v %v", r, err)
		}
		// Only its owner takes a device away.
		_ = notify.Unsubscribe(ctx, db, ana, "https://push.example/ana-phone")
		if c, _ := notify.Devices(ctx, db, eva); c != 1 {
			t.Errorf("someone else took the device away: %d", c)
		}
		_ = notify.Unsubscribe(ctx, db, eva, "https://push.example/ana-phone")
		if c, _ := notify.Devices(ctx, db, eva); c != 0 {
			t.Errorf("still there: %d", c)
		}
	})
}

// A message to hundreds of people: delivered a few at a time, the push
// service's hiccups tried again, its final answers not, and the bookkeeping
// done once at the end.
func TestWebPushToMany(t *testing.T) {
	onBoth(t, func(t *testing.T, db notify.DB) {
		ctx := t.Context()
		rows, err := db.Query(ctx, `INSERT INTO push_subscription (user_id, endpoint, p256dh, auth)
			SELECT gen_random_uuid(), 'https://push.example/' || i, 'k', 'a' FROM generate_series(0, 299) i
			RETURNING user_id, endpoint`)
		if err != nil {
			t.Fatal(err)
		}
		var users []string
		kind := map[string]int{} // user → endpoint number mod 10
		for rows.Next() {
			var user, endpoint string
			if err := rows.Scan(&user, &endpoint); err != nil {
				t.Fatal(err)
			}
			var i int
			_, _ = fmt.Sscanf(endpoint, "https://push.example/%d", &i)
			users = append(users, user)
			kind[user] = i % 10
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()

		var (
			mu             sync.Mutex
			attempts       = map[string]int{}
			inFlight, most atomic.Int32
		)
		ch, err := notify.WebPush(notify.WebPushConfig{Parallel: 8,
			Retry: notify.Retry{Wait: time.Millisecond, MaxWait: 2 * time.Millisecond},
			Deliver: func(_ context.Context, d notify.Delivery) (int, error) {
				now := inFlight.Add(1)
				defer inFlight.Add(-1)
				for m := most.Load(); now > m && !most.CompareAndSwap(m, now); m = most.Load() {
				}
				time.Sleep(100 * time.Microsecond)
				var i int
				_, _ = fmt.Sscanf(d.Subscription.Endpoint, "https://push.example/%d", &i)
				mu.Lock()
				attempts[d.Subscription.Endpoint]++
				n := attempts[d.Subscription.Endpoint]
				mu.Unlock()
				switch i % 10 {
				case 0:
					return 410, nil // gone
				case 1:
					if n == 1 {
						return 503, nil // a hiccup
					}
				case 2:
					return 503, nil // down
				case 3:
					return 400, nil // final
				}
				return 201, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		r, err := ch.Send(ctx, db, users, notify.Message{Title: "The water comes back at 3"})
		var wantReached, wantFailed []string
		for _, u := range users {
			switch kind[u] {
			case 0:
			case 2, 3:
				wantFailed = append(wantFailed, u)
			default:
				wantReached = append(wantReached, u)
			}
		}
		if r.Sent != 210 || !slices.Equal(r.Reached, wantReached) || !slices.Equal(r.Failed, wantFailed) {
			t.Errorf("sent %d, reached %d, failed %d", r.Sent, len(r.Reached), len(r.Failed))
		}
		if err == nil || !strings.Contains(err.Error(), "answered 503 (30 times)") || !strings.Contains(err.Error(), "answered 400 (30 times)") {
			t.Errorf("error %v", err)
		}
		if m := most.Load(); m > 8 || m < 2 {
			t.Errorf("%d deliveries at once", m)
		}
		for e, n := range attempts {
			var i int
			_, _ = fmt.Sscanf(e, "https://push.example/%d", &i)
			want := map[int]int{1: 2, 2: 3}[i%10]
			if want == 0 {
				want = 1
			}
			if n != want {
				t.Errorf("%s: %d attempts, want %d", e, n, want)
			}
		}
		var left, ok int
		if err := db.QueryRow(ctx, `SELECT count(*), count(last_ok_at) FROM push_subscription`).Scan(&left, &ok); err != nil {
			t.Fatal(err)
		}
		if left != 270 || ok != 210 {
			t.Errorf("%d devices left, %d with last_ok_at", left, ok)
		}
	})
}

func TestSubscribeRefusesWhatIsNotASubscription(t *testing.T) {
	bad := map[string]notify.Subscription{
		"empty":        {},
		"http":         sub("http://push.example/x"),
		"not a URL":    sub("https://"),
		"no host":      sub("https:///x"),
		"user in it":   sub("https://user:pass@push.example/x"),
		"another kind": sub("javascript:alert(1)"),
		"too long":     sub("https://push.example/" + strings.Repeat("x", 2000)),
	}
	noKeys := sub("https://push.example/x")
	noKeys.Keys.Auth = ""
	bad["no keys"] = noKeys
	for name, s := range bad {
		// It never gets to the database: there is none.
		if err := notify.Subscribe(t.Context(), nil, uuid(), s, ""); !errors.Is(err, notify.ErrSubscription) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// fake is another channel, like email will be: it knows its own addresses.
type fake struct {
	key     string
	reaches []string
	err     error
	fails   []string
	calls   *int
}

func (f fake) Key() string { return f.key }
func (f fake) Send(context.Context, notify.DB, []string, notify.Message) (notify.Result, error) {
	if f.calls != nil {
		*f.calls++
	}
	return notify.Result{Sent: len(f.reaches), Reached: f.reaches, Failed: f.fails}, f.err
}

func TestNotifier(t *testing.T) {
	ctx, m := t.Context(), notify.Message{Title: "Hi"}
	calls := 0
	n, err := notify.New(notify.Config{Channels: []notify.Channel{
		fake{"a", []string{"3", "1"}, nil, []string{"2", "4"}, &calls},
		fake{"b", []string{"1", "2"}, errors.New("half of it"), []string{"5"}, &calls}}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := n.Send(ctx, nil, []string{"1", "2", "3", "4", "5"}, m)
	// 2 failed in a but was reached by b: it was reached.
	if r.Sent != 4 || !slices.Equal(r.Reached, []string{"1", "2", "3"}) || !slices.Equal(r.Failed, []string{"4", "5"}) {
		t.Errorf("result %+v", r)
	}
	if err == nil || err.Error() != "b: half of it" {
		t.Errorf("error %v", err)
	}

	// Past its Expires, or with an urgency that does not exist, no channel
	// gets it.
	calls = 0
	if r, err := n.Send(ctx, nil, []string{"1"}, notify.Message{Expires: time.Now().Add(-time.Second)}); !errors.Is(err, notify.ErrExpired) ||
		r.Sent != 0 || calls != 0 {
		t.Errorf("expired: %+v %v, %d channels", r, err, calls)
	}
	if _, err := n.Send(ctx, nil, []string{"1"}, notify.Message{Urgency: "now!"}); err == nil || calls != 0 {
		t.Errorf("urgency: %v, %d channels", err, calls)
	}
	if r, err := n.Send(ctx, nil, []string{"1"}, notify.Message{Urgency: notify.UrgencyLow,
		Expires: time.Now().Add(time.Hour)}); r.Sent != 4 || calls != 2 || err == nil {
		t.Errorf("not expired: %+v %v, %d channels", r, err, calls)
	}

	// Without channels, or without a Notifier, nothing happens.
	none, err := notify.New(notify.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []*notify.Notifier{none, nil} {
		if n.Enabled() {
			t.Error("enabled without channels")
		}
		if r, err := n.Send(ctx, nil, []string{"1"}, m); err != nil || r.Sent != 0 {
			t.Errorf("%+v %v", r, err)
		}
	}
	if _, err := notify.New(notify.Config{Channels: []notify.Channel{nil}}); err == nil {
		t.Error("a nil channel was accepted")
	}
	if _, err := notify.New(notify.Config{Channels: []notify.Channel{fake{key: "a"}, fake{key: "a"}}}); err == nil {
		t.Error("the same channel twice was accepted")
	}
	if _, err := notify.WebPush(notify.WebPushConfig{}); err == nil {
		t.Error("Web Push without Deliver was accepted")
	}
}

// What the documentation says about row-level security: the notices under the
// tenant's policy, the devices outside it.
func TestWithRowLevelSecurity(t *testing.T) {
	pool := open(t)
	ctx, role := t.Context(), "r_"+hexID(6)
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var schema string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	exec("CREATE ROLE " + role + " NOLOGIN NOBYPASSRLS")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP OWNED BY "+role+"; DROP ROLE "+role)
	})
	exec("GRANT USAGE ON SCHEMA " + schema + " TO " + role)
	exec("GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA " + schema + " TO " + role)
	for _, table := range []string{"notice", "notice_read"} {
		exec("ALTER TABLE " + table + " ENABLE ROW LEVEL SECURITY")
		exec("ALTER TABLE " + table + " FORCE ROW LEVEL SECURITY")
		exec("CREATE POLICY tenant_isolation ON " + table + ` USING (scope_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
			WITH CHECK (scope_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)`)
	}
	a, b, ana := uuid(), uuid(), uuid()
	in := func(tenant string, f func(db notify.DB) error) error {
		return pg.WithTenant(ctx, pool, tenant, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil {
				return err
			}
			return f(pg.Pgx(tx))
		})
	}
	if err := in(a, func(db notify.DB) error {
		_, err := notify.Sync(ctx, db, a, []notify.Notice{{Key: "hot", Level: notify.Bad, Title: "Too warm"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// Even asking for the other tenant's scope, nothing comes out or goes in.
	if err := in(b, func(db notify.DB) error {
		ns, err := notify.OpenFor(ctx, db, a, ana, nil, 0)
		if len(ns) != 0 {
			t.Errorf("another tenant's notices: %+v", ns)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := in(b, func(db notify.DB) error {
		_, err := notify.Sync(ctx, db, a, []notify.Notice{{Key: "fake", Title: "x"}})
		return err
	}); err == nil {
		t.Error("a notice was opened in another tenant")
	}
	if err := in(a, func(db notify.DB) error {
		ns, err := notify.ClaimUnpushed(ctx, db, a)
		if keys(ns) != "hot" {
			t.Errorf("claimed %s", keys(ns))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The devices, without a tenant.
	if err := notify.Subscribe(ctx, pg.Pgx(pool), ana, sub("https://push.example/a"), ""); err != nil {
		t.Fatal(err)
	}
}
