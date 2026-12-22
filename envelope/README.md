# envelope

Encryption at rest for what a database must not hold in the clear:
certificates, bank accounts, identity documents. AES-256-GCM, a data key per
record or per value, master keys that rotate without touching the data.

```
go get github.com/sociodo/socio-libs/envelope
```

```go
keys, err := envelope.New(envelope.Config{
    Keys:   cfg.MasterKeys, // "v2:BASE64,v1:BASE64": the first one encrypts
    MACKey: cfg.SearchKey,  // only if you use MAC
})
```

The keys come from the application's configuration. This package reads no
environment, and no error it returns contains a key.

## Two shapes, one keyring

| | A record with several secrets | A single value |
|---|---|---|
| Functions | `NewDataKey`, `OpenDataKey`, `Rewrap` | `SealValue`, `OpenValue`, `RewrapValue` |
| Columns | version (`text`), wrapped key (`bytea`) and one `bytea` per secret | one `bytea` |
| Rotating rewrites | the wrapped key | the blob's header |

They came from two applications that already had encrypted data. The formats
are not compatible with each other, and both are frozen: `testdata` holds data
sealed by each application before this package existed, and a test opens it.
Pick one per column.

## Context

Every call takes a context: what the piece is and which record it belongs to
(`"issuer/7/password"`). A blob copied to another row or column does not open.
It is not stored, so it must be built the same way forever.

## Rotating the master key

1. `NewMasterKey("v2")`, and put it **first** in the configuration.
2. Rewrap every row whose version is not `Active()`, in batches.
3. When none is left, remove the old key.

## Searching

`MAC(context, value)` is an HMAC-SHA256 to store beside an encrypted value: a
unique index or an exact search works on it. Normalize the value first, and put
the organization in the context. That key is not rotated: changing it means
computing every hash again.

## What it does not do

It does not protect from who has the application's memory or its
configuration: it protects a stolen database or backup. Losing the master keys
is losing the data.
