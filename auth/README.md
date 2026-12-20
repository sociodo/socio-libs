# auth

The authentication and permission pieces that **don't depend on any schema**:
the catalog of roles and actions, the explanation of a refusal, the login
brute-force brake, and password hashing.

```
go get github.com/sociodo/socio-libs/auth
```

Four packages, independent of each other. Use one without the others.

## `auth/rbac` — permissions, and the explanation

Checking a permission is the easy part: a map. What almost no system does is
answer the next question. When someone is told *"you don't have permission"*,
what they need to know is **who to ask** — and that sentence ends up
hand-written on every screen, where it falls out of sync the moment the matrix
changes.

```go
var Permissions = rbac.MustNew(rbac.Config{
    Roles: []rbac.Role{
        {Key: "principal", Label: "management",    Rank: 0},
        {Key: "registrar", Label: "the registrar", Rank: 1},
        // Holds permissions, but is never suggested to anyone: not staff.
        {Key: "parent", Label: "families", Rank: 9, NotSuggested: true},
    },
    Actions: map[string]string{
        "docs.void":   "void a document",
        "docs.issue":  "issue official documents",
        "grades.view": "see the grades",
    },
    Grants: map[string][]string{
        "principal": {"docs.void", "docs.issue", "grades.view"},
        "registrar": {"docs.issue", "grades.view"},
        "parent":    {"grades.view"},
    },
})

Permissions.Can("registrar", "docs.void")   // false
Permissions.Explain("docs.void")
// "You can't void a document. Management can."
```

`Explain` comes out of the same matrix that decides, so it cannot drift: the day
management loses that permission, the sentence changes on its own. A "you don't
have permission" message that also says **who to ask** saves the half hour of
going around the office.

`NotSuggested` is the detail that makes it usable in practice. A parent may hold
`grades.view`, but telling a registrar *"ask the families"* is nonsense. The
role keeps the permission and leaves the suggestions.

### The wording is yours

`Explain` produces a sentence a person reads. The library ships the mechanism,
not the tone — and certainly not the language:

```go
cfg.Phrases = rbac.Phrases{
    NoOne: "No puedes %s, y ahora mismo no puede nadie.",
    One:   "No puedes %s. Lo puede hacer %s.",
    Many:  "No puedes %s. Lo pueden hacer %s.",
    Or:    "o",
}
```

The zero value is English. Only the application knows how it talks to its users.

### Validate, at start-up

```go
rbac.MustNew(cfg)   // = New + Validate, panics on a bad catalog
```

`Validate` rejects an incoherent configuration **when the process starts**,
not when someone finally presses the button:

- a granted action with no label — the screen would show `docs.void`, which is
  a name that means nothing to the person reading it;
- an orphan label, which means someone deleted an action halfway or misspelled
  it and the real permission was left nameless;
- a role granting an action missing from the catalog — the typo that makes a
  permission **never** be granted while nobody understands why;
- a label that breaks the sentence it is read inside, by starting with a capital
  or ending in a period.

The discipline travels with the library instead of being rewritten, badly, in
every project.

Also: `CanAll`, `CanAny`, `RolesWith`, `OnlyOne`, `ActionLabel`.

## `auth/throttle` — login brute-force brake

```go
t := throttle.New()
key := throttle.Key(email, throttle.ClientIP(r, 1)) // 1 = one proxy of yours in front

ok, mins := t.Attempt(key, time.Now())   // reserves the attempt BEFORE checking
if !ok {
    // "Too many attempts. Try again in N minutes."
}
if auth.CheckPassword(hash, password) {
    t.Success(key)   // a success clears the history
}
```

`Attempt` counts the attempt before the password is checked, so there is no
gap to race through. The older `Blocked` → check → `Failure` sequence has one:
two hundred requests sent at once all pass `Blocked` before the first
`Failure` lands, and get two hundred guesses instead of five. `Blocked` and
`Failure` stay for the code that uses them.

Defaults: 5 attempts, a 15-minute lock, and failures forgotten after 15 minutes
— so that three mistakes in March and two in July don't add up to a lock. Tune
with `NewWith(throttle.Config{...})`; the zero value of each field keeps the
default.

Keys are stored as a fixed-size hash and the brake tracks at most `MaxKeys`
of them (a million by default, about 100 MB at the worst). When it is full of
live entries, a key it has never seen is **refused**, not let through
untracked: a flood of distinct keys must not switch the brake off. An IPv6
address counts as its /64, since one machine can pick a fresh address from its
/64 for every attempt.

The key combines email **and** IP. Keyed on email alone, anyone can lock a
colleague's account on purpose; keyed on IP alone, a whole office behind one NAT
locks itself out as soon as two people mistype.

`ClientIP(r, n)` takes the IP that **your own** proxies wrote: the entry `n`
places from the right of `X-Forwarded-For` (one for a Traefik or Caddy in
front, two with a CDN before it). Anything further left was written by the
client. If the application can also be reached without going through those
proxies, a client can write the header itself: close that path. `ClientIP`
only ever returns a valid address, never header text. The older
`KeyOf(email, r)` is **deprecated**: it takes the first entry, which the client
controls, so forging a new one per attempt dodges the brake.

The brake is per email **and** IP, on purpose (no one can lock a colleague out
from elsewhere). It does not stop an attacker who spreads guesses for one
account across many addresses; a per-account counter would, at the price of
letting anyone lock that account. That trade-off is the application's.

**It lives in memory, and that is a decision, not an oversight.** Across several
instances behind a load balancer the brake is split and loosens. Putting it in
Redis would fix that, and would add a dependency and two new failure modes to a
problem a single process already solves for the most part. When there is more
than one instance, replace this; until then, an imperfect brake beats no brake.

## `auth/session` — the schema-free half of a session

The random token, the hash you store instead of it, the cookie that carries it,
and the two checks every form needs:

```go
cookie := session.Cookie{Name: "__Host-session", TTL: 12 * time.Hour}

token, hash := session.NewToken()   // store hash (and session.NewCSRF()), never token
cookie.Set(w, token)

hash := session.Hash(cookie.Read(r)) // look the session up by this
if r.Method != "GET" && !session.CSRFOK(r, row.CSRF) { /* 403 */ }

if !session.SameOrigin(r) { /* the login form, posted from another site */ }
```

The cookie is always HttpOnly, Secure, SameSite=Lax, `Path=/` and without
`Domain`, so it qualifies for the `__Host-` prefix: the browser then refuses a
cookie of that name set by a subdomain or over plain http. An empty `Name`
panics instead of being dropped silently by `net/http`; a zero `TTL` makes a
browser-session cookie.

`CSRFOK` reads the header only, which fits pages that send requests with htmx
or `fetch`; a plain HTML form cannot set a header. `SameOrigin` trusts
`Sec-Fetch-Site` and otherwise compares `Origin`'s host with `Host`, ignoring
case and the default port. Go 1.25's `http.CrossOriginProtection` is the same
idea as middleware.

The table, the user it points to and the tenant it has selected stay in the
application: they are the part that depends on the schema.

## `auth` — passwords

bcrypt at `auth.Cost` (bcrypt's default, 10), and a comparison that doesn't
leak through timing.

```go
hash, err := auth.HashPassword("the user's password")
if auth.CheckPassword(hash, attempt) { /* in */ }
```

bcrypt reads only the first 72 bytes: `HashPassword` refuses anything longer
with `auth.ErrPasswordTooLong` (bytes, not characters: 25 `€` are 75 bytes) and
`CheckPassword` never matches it, so two long passwords sharing their first 72
bytes cannot both open an account. Tell the user the limit; never cut the
password for them.

When the login names an account that does not exist, call
`auth.CheckPasswordWithoutUser(attempt)`: it spends the time of a real check
and returns false. Without it, a real account answers in bcrypt's ~60 ms and a
made-up one in microseconds, and the response time lists who has an account.

That only works if the two cost the same. The dummy check runs against a hash
made at `auth.Cost` when the program starts (so the first login doesn't pay
for making it), and every hash `HashPassword` stores is at `auth.Cost`. Hashes
imported from another system, or made at another cost, answer in a different
time and give the list back: find them with `bcrypt.Cost` and rehash them at
the next successful login.

`CheckPassword` returns a `bool` and not an `error` on purpose: the caller can
only do one thing with the answer, and an `error` invites distinguishing
"doesn't match" from "the hash is corrupt" — a distinction you must never expose
to whoever is trying to get in.

## What this is not

There is **no middleware and no session store**. Resolving session → user → membership → tenant
depends on how each database is shaped, and making that generic with interfaces
costs more complexity than it saves: it's two hundred lines each application
writes once and never touches again.
