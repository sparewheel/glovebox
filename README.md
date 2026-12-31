# glovebox

A key-value store and cache in a single binary: strings, hashes, lists, sets
and sorted sets, in memory and optionally on disk.
Written from scratch in Go with the standard library only, MIT licensed.

> **Early development.** Do not use it in production yet.

## Install

With [Homebrew](https://brew.sh) on macOS or Linux:

```sh
brew tap sparewheel/tap
brew trust --formula sparewheel/tap/glovebox
brew install glovebox
```

Homebrew 7 loads formulae from third-party taps only after `brew trust`.
It builds glovebox from source, so it installs Go as a build dependency.

Or with Go 1.27 or newer:

```sh
go install github.com/sparewheel/glovebox/cmd/glovebox@latest
```

Or download a binary for macOS or Linux from the
[releases](https://github.com/sparewheel/glovebox/releases). `SHA256SUMS` there
has the checksums.

Or run the Docker image, for amd64 and arm64:

```sh
docker run -d --name glovebox -p 127.0.0.1:7461:7461 \
  -e GLOVEBOX_PASSWORD="$(openssl rand -hex 32)" \
  -v glovebox:/data ghcr.io/sparewheel/glovebox

docker exec glovebox /glovebox cli ping
```

The container needs a password. By default it runs without TLS, so publish the
port on a loopback address or a private network only. For TLS, mount the files
and give the whole command:

```sh
docker run -d -p 7461:7461 -v glovebox:/data -v ./secrets:/secrets:ro \
  ghcr.io/sparewheel/glovebox server -addr 0.0.0.0:7461 -dir /data \
  -password-file /secrets/password \
  -tls-cert /secrets/cert.pem -tls-key /secrets/key.pem
```

The server runs as user 65532, which must be able to read the mounted files.

## Run as a service

```sh
brew services start glovebox   # start now and at login
brew services stop glovebox
```

Logs go to `$(brew --prefix)/var/log/glovebox.log`.
The service keeps its data in `$(brew --prefix)/var/glovebox`.

## Quick start

```sh
glovebox server -dir data
```

The server listens on `127.0.0.1:7461` (change it with `-addr`) and keeps its
data in `./data`; see [Persistence](#persistence). Stop it with Ctrl+C:
requests already received are answered first.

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

Collections:

```sh
glovebox cli hset user:1 name Ada lang Go   # 2
glovebox cli hget user:1 name               # Ada
glovebox cli rpush queue job1 job2          # 2
glovebox cli lpop queue                     # job1
glovebox cli sadd tags go db go             # 2
glovebox cli zadd scores 120 ada 95 bob     # 2
glovebox cli zrange scores 0 -1 rev         # ada 120, then bob 95
glovebox cli scan 0 match 'user:*'          # the next cursor, then the keys
```

Publish/subscribe and atomic batches:

```sh
glovebox cli subscribe news                       # prints news<TAB>message lines until Ctrl+C
glovebox cli publish news "hello"                 # in another terminal: 1, the subscribers reached
glovebox cli exec set a 1 ';' incr n ';' get a    # OK, 1, 1: run as one batch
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

### Keys and strings

| Command   | Arguments                    | Result                                       |
|-----------|------------------------------|----------------------------------------------|
| `PING`    | none                         | `PONG`                                       |
| `INFO`    | none                         | the state of the server                      |
| `GET`     | key                          | the value, or an error if not found          |
| `SET`     | key, value, [ttl], [nx]      | `OK`; with `nx`, an error if the key exists  |
| `DEL`     | key...                       | number of keys removed                       |
| `EXISTS`  | key...                       | number of keys found                         |
| `EXPIRE`  | key, duration                | 1, or 0 if the key does not exist            |
| `TTL`     | key                          | time left, `no ttl`, or an error if missing  |
| `PERSIST` | key                          | 1 if a TTL was removed, else 0               |
| `INCR`    | key, [by]                    | the new value                                |
| `DECR`    | key, [by]                    | the new value                                |
| `TYPE`    | key                          | `string`, `hash`, `list`, `set` or `zset`    |
| `SCAN`    | cursor, [match pattern], [type kind], [count n] | the next cursor, then some keys |

`SET` replaces the value and any TTL the key had. `INCR` and `DECR` work on
values that are decimal integers, start from 0 for a missing key and keep the
key's TTL. An expired key behaves as if it did not exist; the server also
removes expired keys in the background.

`SCAN` walks the keys in pages: start with cursor 0 and repeat with the cursor
it prints until that is 0 again. A key that exists for the whole walk shows up
exactly once. `count` (10 by default, at most 1024) is roughly how many keys
one call looks at, so a page may be short or empty before the walk is over.
Patterns take `*`, `?`, `[abc]`, `[a-z]`, `[^a]` and `\x`. A cursor is good
only until the server restarts.

### Hashes

| Command   | Arguments                            | Result                              |
|-----------|--------------------------------------|-------------------------------------|
| `HSET`    | key, field, value, [field, value]... | number of new fields                |
| `HGET`    | key, field                           | the value, or an error if not found |
| `HDEL`    | key, field...                        | number of fields removed            |
| `HLEN`    | key                                  | number of fields                    |
| `HGETALL` | key                                  | every field with its value          |
| `HINCRBY` | key, field, by                       | the new value                       |

### Lists

| Command          | Arguments        | Result                                 |
|------------------|------------------|----------------------------------------|
| `LPUSH`, `RPUSH` | key, value...    | the new length                         |
| `LPOP`, `RPOP`   | key, [count]     | up to count values, 1 by default       |
| `LLEN`           | key              | the length                             |
| `LRANGE`         | key, start, stop | the values from start to stop          |
| `LTRIM`          | key, start, stop | `OK`; only start to stop stay          |

Indexes start at 0, and -1 is the last value. `LPUSH a b` leaves `b` first.

### Sets

| Command     | Arguments      | Result                   |
|-------------|----------------|--------------------------|
| `SADD`      | key, member... | number of new members    |
| `SREM`      | key, member... | number of members removed |
| `SISMEMBER` | key, member    | 1 or 0                   |
| `SCARD`     | key            | number of members        |
| `SMEMBERS`  | key            | every member             |

### Sorted sets

| Command              | Arguments                                    | Result                               |
|----------------------|----------------------------------------------|--------------------------------------|
| `ZADD`               | key, score, member, [score, member]...       | number of new members                |
| `ZREM`               | key, member...                               | number of members removed            |
| `ZSCORE`             | key, member                                  | the score, or an error if not found  |
| `ZINCRBY`            | key, by, member                              | the new score                        |
| `ZCARD`              | key                                          | number of members                    |
| `ZRANK`, `ZREVRANK`  | key, member                                  | the rank from the lowest or highest score |
| `ZRANGE`             | key, start, stop, [rev]                      | members with scores, by rank         |
| `ZRANGEBYSCORE`      | key, min, max, [rev], [limit offset count]   | members with scores from min to max  |

Members are ordered by score, and members with equal scores by name. Scores
are 64-bit floats; `-inf` and `+inf` work, NaN does not. In `ZRANGEBYSCORE`,
`(1` leaves 1 out, and with `rev` the bounds still go min, then max.

### Publish/subscribe

| Command     | Arguments         | Result                                           |
|-------------|-------------------|--------------------------------------------------|
| `PUBLISH`   | channel, message  | number of subscribers the message was queued for |
| `SUBSCRIBE` | channel...        | a `channel<TAB>message` line per message, until Ctrl+C |

Nothing is stored: a message reaches the connections subscribed to its channel
when it is published, and is lost if there are none. Each subscriber gets
messages in the order they were published. Channels are 1 to 65535 bytes and
have nothing to do with keys.

Messages for one subscriber wait in the server until it reads them, up to
`-push-buffer` MiB (8 by default, 1 to 1024). A subscriber that falls further
behind is disconnected, so it never slows down the publishers or the other
subscribers.

### Atomic batches

`exec` runs up to 512 commands, separated by `;` words, as one batch:

```
127.0.0.1:7461> exec set a 1 ; incr n 5 ; get a
OK
5
1
```

- No other client's command runs between the commands of a batch.
- Its changes reach the journal as one record: after a crash, all of them are
  there or none.
- There is no rollback. A command that fails, for example with `WRONG_TYPE`,
  prints its error in its place, the others still run, and `exec` exits with 1.
- A batch with a mistake in any command, such as missing arguments or an
  unknown command, is refused whole before anything runs.
- `exec`, `subscribe` and `publish` cannot be part of a batch.
- The results of all commands together are at most 64 MiB. A read past that
  fails with `BAD_REQUEST`, and a pop past it takes nothing off the list.

In a shell, quote the `;`: `glovebox cli exec set a 1 ';' incr n`.

### Kinds of value

A key holds one kind of value. `SET` replaces whatever the key held; any other
command on a key of another kind fails with `WRONG_TYPE` and changes nothing.
A missing key reads as an empty collection, and removing the last element
deletes the key. A TTL applies to the whole key.

Keys are 1 to 65535 bytes, fields and members up to 65535, values up to
64 MiB. The fields, members and values of one command are at most 64 MiB
together, and so are the elements of one result: ask for a smaller range if a
result would be larger.

## Persistence

Without `-dir` the server keeps the data in memory only, which suits a cache.
With `-dir`, every change goes to a journal in that directory before the client
gets an answer, and the server loads the data back when it starts:

```sh
glovebox server -dir /var/lib/glovebox -fsync everysec
```

`-fsync` says when the journal is forced to the disk:

| Mode       | When                    | What a power cut can lose            |
|------------|-------------------------|--------------------------------------|
| `always`   | before every answer     | nothing that was answered            |
| `everysec` | once a second (default) | up to the last second                |
| `no`       | when the OS decides     | whatever the OS had not written yet  |

In every mode a crash of the server itself, even `kill -9`, loses nothing that
was answered: the change is already in the file, and the OS writes it out.
Writes that arrive together share one sync. On macOS `always` is much slower
than on Linux, since a sync there waits for the drive itself (`F_FULLFSYNC`).

The changes of one `exec` go to the journal as a single record. A crash keeps
all of them or none, even one that cuts the journal off in the middle of the
batch.

When the journal grows past 64 MiB and twice the size of the last snapshot,
the server writes a snapshot of all keys in the background and starts a new
journal. Every kind of value is saved with its TTL. TTLs are stored as
absolute times, so keys keep expiring while the server is off.

If the server stopped in the middle of a write, the cut-off end of the journal
is dropped with a warning in the log, which names the `.torn-*` file in the
data directory that keeps a copy of it. Nothing reads that file again, so you
may delete it. Damage found anywhere else stops the server from starting
instead of losing data silently. If writing the journal fails,
the server answers every command with `UNAVAILABLE` until it is restarted.
Only one server can use a directory at a time.

### Upgrading from v0.0.5

v0.1.0 uses the same data format, so you can switch in both directions. The
Homebrew formula has moved to its own tap: `brew update` switches to it, or run
`brew tap sparewheel/tap` yourself.

### Upgrading from v0.0.4

v0.0.5 reads data directories written by v0.0.4. Once v0.0.5 has journaled an
`exec` that changed more than one thing, v0.0.4 can no longer read the
directory, so go back only before that.

### Upgrading from v0.0.3

v0.0.4 reads data directories written by v0.0.3. Once v0.0.4 has stored a
hash, list, set or sorted set in a directory, v0.0.3 can no longer read it, so
go back only before that.

v0.0.4 fixes a bug that could lose a key at startup. If a key's TTL was changed
after it was set, for example `SET k v ttl 10s` and then `EXPIRE k 1h` or
`PERSIST k`, and the server restarted after the first TTL had passed, v0.0.3
deleted the key while loading the journal. Now loading never looks at the
clock, and the deletion of an expired key goes to the journal like any other
change, so a restart brings back exactly what was there.

## Security

Without a password the server listens on loopback addresses only. To reach it
from other machines, give it a password and a TLS certificate:

```sh
glovebox server -addr 0.0.0.0:7461 -password-file password \
  -tls-cert cert.pem -tls-key key.pem
glovebox cli -addr db.example.com:7461 -password-file password -tls ping
```

- The password is 1 to 1024 bytes. It comes from `-password-file`, or from
  `GLOVEBOX_PASSWORD` if there is no such flag. Use a long random one, such as
  the output of `openssl rand -hex 32`.
- `cli -tls` trusts the certificates of the system; `-tls-ca cert.pem` trusts
  the ones in that file instead, for example a self-signed one.
- `-allow-plaintext` lets the server listen on any address without TLS. The
  password and the data are then readable on the network, so use it in private
  networks only.
- The certificate is read at startup: restart the server after renewing it.

## Memory limit

`-max-memory` limits the memory for the data, in MiB. `-eviction` says what
happens when a command needs more:

| Policy | At the limit                                                        |
|--------|---------------------------------------------------------------------|
| `none` | commands that add data fail with `OUT_OF_MEMORY` (default)          |
| `lru`  | keys that were not used for long are deleted to make room           |

Use `lru` for a cache: with `-dir` too, evicted keys are gone for good. It looks
at a few random keys and deletes the least recently used of them.

The size of the data is an estimate, and the process takes more than that:
garbage not collected yet, connection buffers and snapshots come on top. Leave
the server about twice the limit.

## Monitoring

`glovebox cli info` prints the state of the server: version, uptime,
connections, commands, keys, memory and the journal.

For Prometheus, serve the same numbers over HTTP:

```sh
glovebox server -metrics-addr 127.0.0.1:7462
curl http://127.0.0.1:7462/metrics
```

The metrics have neither a password nor TLS, so the address must be a loopback
one. `-metrics-public` allows any address, for private networks only. The
metrics hold no keys and no values.

Worth an alert:

- `glovebox_journal_ok == 0`: the disk failed and every command is refused.
- `glovebox_memory_used_bytes` near `glovebox_memory_max_bytes` with
  `-eviction none`: writes are about to fail.
- `rate(glovebox_auth_failures_total[5m]) > 0`: someone is guessing the
  password, or a client has an old one.

## Go client

```go
import (
	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/protocol"
)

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

// Collections.
_, err = c.HSet(ctx, "user:1", client.FieldValue{Field: "name", Value: []byte("Ada")})
_, err = c.RPush(ctx, "queue", []byte("job1"), []byte("job2"))
jobs, err := c.LPop(ctx, "queue", 1)
_, err = c.ZAdd(ctx, "scores", client.ScoredMember{Member: "ada", Score: 120})
top, err := c.ZRevRange(ctx, "scores", 0, 9) // the ten highest scores

// Every key that starts with user:, page by page.
for cursor := uint64(0); ; {
	keys, next, err := c.Scan(ctx, cursor, client.ScanOptions{Match: "user:*"})
	if err != nil {
		return err
	}
	// use keys
	if cursor = next; cursor == 0 {
		break
	}
}

// Publish/subscribe. A Subscriber is a connection of its own.
sub, err := client.DialSubscriber(ctx, "127.0.0.1:7461", "news")
if err != nil {
	return err
}
defer sub.Close()

go func() {
	for m := range sub.Messages() {
		fmt.Printf("%s: %s\n", m.Channel, m.Payload)
	}
	// sub.Err() says why Messages was closed: nil after Close.
}()

n, err := c.Publish(ctx, "news", []byte("hello")) // n subscribers got it

// An atomic batch of requests from the protocol package.
replies, err := c.Exec(ctx,
	protocol.Incr{Key: "x", Delta: 1},
	protocol.Incr{Key: "y", Delta: 1},
)
x, err := replies[0].Int() // also the error of that one request, if it failed
```

With a password or TLS, connect through a `Dialer`:

```go
d := client.Dialer{Password: password, TLS: &tls.Config{}}
c, err := d.Dial(ctx, "db.example.com:7461")
sub, err := c.NewSubscriber(ctx, "news") // same server and settings
```

A `Client` is safe for concurrent use. Every method takes a `context.Context`
for timeouts and cancellation. A request the server refuses returns a
`*client.Error`, with `Status` set to `protocol.StatusWrongType` for a key of
another kind; the connection stays usable after it.

A `Subscriber` reads its connection all the time and keeps up to 8 MiB of
messages for the reader of `Messages`. Past that it stops with
`client.ErrSlow`. `Subscribe` and `Unsubscribe` may be called from the
goroutine that reads `Messages`.

An `*client.Error` from `Exec` itself with `BAD_REQUEST` or `UNKNOWN_COMMAND`
means the batch was refused whole and nothing ran. The reply of each request
is decoded with the method for that command, such as `Reply.Count` or
`Reply.Value`, which also returns the request's own error.

## Benchmarks

```sh
go test -run='^$' -bench=. -count=6 -timeout=60m ./internal/engine ./internal/server
```

They measure requests over loopback, writes to the journal, the pause when a
snapshot starts and the time to load the data. Compare results from the same
idle machine only. `-short` uses a small keyspace.

## Protocol

glovebox speaks its own binary protocol, described in
[docs/PROTOCOL.md](docs/PROTOCOL.md). It is not compatible with Redis clients.

Clustering, replication, Lua and RESP are out of scope for v0.1.

## License

[MIT](LICENSE)
