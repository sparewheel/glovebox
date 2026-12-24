# glovebox

A key-value store and cache in a single binary.
Written from scratch in Go with the standard library only, MIT licensed.

> **Early development.** Data lives in memory only and is lost on restart.
> There is no authentication yet, so the server listens on loopback addresses only. Do not use it in production.

## Install

With [Homebrew](https://brew.sh) on macOS or Linux:

```sh
brew tap sparewheel/glovebox https://github.com/sparewheel/glovebox
brew trust --formula sparewheel/glovebox/glovebox
brew install glovebox
```

Homebrew 7 loads formulae from third-party taps only after `brew trust`.
It builds glovebox from source, so it installs Go as a build dependency.

Or with Go 1.27 or newer:

```sh
go install github.com/sparewheel/glovebox/cmd/glovebox@latest
```

## Run as a service

```sh
brew services start glovebox   # start now and at login
brew services stop glovebox
```

Logs go to `$(brew --prefix)/var/log/glovebox.log`.

## Quick start

```sh
glovebox server
```

The server listens on `127.0.0.1:7461`; change it with `-addr`. Stop it with
Ctrl+C: requests already received are answered first.

In another terminal:

```sh
glovebox cli set greeting "hello world"   # OK
glovebox cli get greeting                 # hello world
glovebox cli set session abc ttl 30m      # OK, expires in 30 minutes
glovebox cli ttl session                  # 29m59.998s
glovebox cli set lock 1 ttl 10s nx        # OK, or exit code 1 if lock exists
glovebox cli incr visits                  # 1
glovebox cli incr visits 10               # 11
glovebox cli del greeting                 # 1
```

Durations look like `10s`, `1h30m` or `250ms`. Run `glovebox help` for all
commands.

Run `glovebox cli` without a command for an interactive session. Quote values
with spaces as in a shell:

```
127.0.0.1:7461> set greeting "hello world"
OK
127.0.0.1:7461> get greeting
hello world
```

## Commands

| Command   | Arguments                    | Result                                       |
|-----------|------------------------------|----------------------------------------------|
| `PING`    | none                         | `PONG`                                       |
| `GET`     | key                          | the value, or an error if not found          |
| `SET`     | key, value, [ttl], [nx]      | `OK`; with `nx`, an error if the key exists  |
| `DEL`     | key...                       | number of keys removed                       |
| `EXISTS`  | key...                       | number of keys found                         |
| `EXPIRE`  | key, duration                | 1, or 0 if the key does not exist            |
| `TTL`     | key                          | time left, `no ttl`, or an error if missing  |
| `PERSIST` | key                          | 1 if a TTL was removed, else 0               |
| `INCR`    | key, [by]                    | the new value                                |
| `DECR`    | key, [by]                    | the new value                                |

Keys are 1 to 65535 bytes, values up to 64 MiB. `SET` replaces the value and
any TTL the key had. `INCR` and `DECR` work on values that are decimal
integers, start from 0 for a missing key and keep the key's TTL. An expired key
behaves as if it did not exist; the server also removes expired keys in the
background.

## Go client

```go
import "github.com/sparewheel/glovebox/client"

c, err := client.Dial(ctx, "127.0.0.1:7461")
if err != nil {
	return err
}
defer c.Close()

if err := c.Set(ctx, "greeting", []byte("hello")); err != nil {
	return err
}

value, err := c.Get(ctx, "greeting")
if errors.Is(err, client.ErrNotFound) {
	// no such key
}

// A key that expires, and a lock that only one caller gets.
err = c.Set(ctx, "session", token, client.WithTTL(30*time.Minute))
locked, err := c.SetNX(ctx, "lock", []byte("1"), client.WithTTL(10*time.Second))

visits, err := c.Incr(ctx, "visits")
ttl, err := c.TTL(ctx, "session") // client.NoTTL if the key does not expire
```

A `Client` is safe for concurrent use. Every method takes a `context.Context`
for timeouts and cancellation. A request the server refuses returns a
`*client.Error`; the connection stays usable after it.

## Protocol

glovebox speaks its own binary protocol, described in
[docs/PROTOCOL.md](docs/PROTOCOL.md). It is not compatible with Redis clients.

## Roadmap

- Persistence: append-only log with checksums, snapshots
- Hashes, lists, sets, sorted sets
- Pub/sub and transactions
- Authentication, TLS, memory limits, metrics

Clustering, replication, Lua and RESP are out of scope for v0.1.

## License

[MIT](LICENSE)
