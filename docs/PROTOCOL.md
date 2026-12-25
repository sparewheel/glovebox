# glovebox protocol, version 1

A binary request/response protocol over TCP. All fixed-size integers are
big-endian. The default port is 7461.

## Handshake

The client sends 5 bytes: the ASCII string `GLBX` and a version byte (`1`).
The server answers with the same 5 bytes, carrying its own version. If the
versions differ, the server closes the connection after answering. If the magic
is wrong, it closes the connection without answering.

## Frames

```
request:   length u32 | id u32 | command u8 | arguments
response:  length u32 | id u32 | status  u8 | arguments
push:      length u32 | id u32 = 0 | kind  u8 | arguments
```

- `length` counts every byte after the length field, so it is at least 5.
- `id` is chosen by the client and copied into the response. `0` is reserved
  for push frames, which the server sends on its own, see
  [Publish/subscribe](#publishsubscribe); it must not be used in requests.
- An argument is a `uvarint` length followed by that many bytes. Arguments
  repeat until the end of the frame.

A client may send several requests without waiting for responses. The server
answers in request order.

## Values in arguments

| Type     | Encoding                                                       |
|----------|----------------------------------------------------------------|
| bytes    | the argument as is                                             |
| u64      | an argument of exactly 8 bytes                                 |
| i64      | a u64 holding the two's complement of the number               |
| f64      | a u64 holding the IEEE 754 bits of the number                  |
| duration | a u64 number of milliseconds; clients round up, so a positive duration never becomes 0 |
| flags    | a u64 bit mask; any bit the command does not define is a `BAD_REQUEST`, so a server never silently ignores an option it does not know |

A list, such as the fields of `HSET` or the values in the response to
`LRANGE`, takes one argument per element, or two for a pair such as a field
and its value, until the end of the frame.

## Limits

| What                                         | Limit             |
|----------------------------------------------|-------------------|
| Key                                          | 1 to 65535 bytes  |
| Field or member                              | 0 to 65535 bytes  |
| Value                                        | 64 MiB            |
| Fields, members and values of one request    | 64 MiB together   |
| Elements of one response                     | 64 MiB together   |
| Time to live                                 | 0 to 100 years    |
| Channel                                      | 1 to 65535 bytes  |
| Message                                      | 64 MiB            |
| Requests in one `EXEC`                       | 512               |
| Arguments per request                        | 1024              |
| `length`                                     | 65 MiB (68157440) |

A response may hold any number of arguments within `length`.

## Commands

### Keys and strings

| Code | Command   | Arguments                    | Response on success                          |
|------|-----------|------------------------------|----------------------------------------------|
| 1    | `PING`    | none                         | `OK`                                         |
| 2    | `GET`     | key                          | `OK` with the value, or `NOT_FOUND`          |
| 3    | `SET`     | key, value, [ttl, flags]     | `OK` with u64: 1 if stored, 0 if not         |
| 4    | `DEL`     | key...                       | `OK` with u64: the number of keys removed    |
| 5    | `EXISTS`  | key...                       | `OK` with u64: the number of keys found      |
| 6    | `EXPIRE`  | key, ttl                     | `OK` with u64: 1 if the key exists, 0 if not |
| 7    | `TTL`     | key                          | see below                                    |
| 8    | `PERSIST` | key                          | `OK` with u64: 1 if a TTL was removed        |
| 9    | `INCR`    | key, delta (i64)             | `OK` with i64: the new value                 |
| 10   | `TYPE`    | key                          | `OK` with the kind's name, or `NOT_FOUND`    |
| 11   | `SCAN`    | cursor (u64), count (u64), pattern, kind | `OK` with u64: the next cursor, then keys |

A key repeated in `DEL` is removed once; in `EXISTS` it is counted each time.

### SET

`ttl` and `flags` are optional and go together: either both or neither.
Without them `SET` stores a value that does not expire.

- `ttl` is a duration; 0 means the key does not expire.
- `flags`: bit 0 is `NX`, store only if the key does not exist.

`SET` replaces the value and any TTL the key had, whatever kind of value the
key held. With `NX` and an existing key, nothing changes and the response is 0.

### Time to live

- A TTL belongs to the whole key, whatever kind of value it holds.
- `EXPIRE` with ttl 0 deletes the key at once.
- `TTL` answers `NOT_FOUND` for a missing key, `OK` with no arguments for a key
  that does not expire, and otherwise `OK` with the remaining time as a duration,
  rounded up to a millisecond.
- A key whose time to live has passed behaves as if it did not exist. The
  server deletes it on the next access, and also checks keys with a TTL in the
  background, so expired keys nobody reads do not stay in memory.

### INCR

The value is stored as a decimal string, so `GET` returns e.g. `42`. A
missing key counts as 0. The key keeps its TTL. A value that is not a decimal
i64, or a result that does not fit into i64, gives `BAD_REQUEST` and leaves
the value unchanged. `DECR` is `INCR` with a negative delta.

### TYPE and SCAN

`TYPE` names the kind of value: `string`, `hash`, `list`, `set` or `zset`.

`SCAN` walks all keys in pages. Start with cursor 0 and repeat with the cursor
from the response until it is 0 again. A key that exists for the whole walk is
returned exactly once; a key added or removed meanwhile may or may not be. A
cursor is valid only until the server restarts.

- `count` is roughly how many keys one call looks at, 1 to 1024, or 0 for 10.
  A page may hold fewer keys than that, or none, before the walk is over.
- `pattern` selects keys by a glob; empty selects all. `*` is any bytes, `?`
  one byte, `[abc]` and `[a-z]` one of the bytes, `[^a]` or `[!a]` any other
  byte, and `\x` the byte `x` itself. A malformed pattern is a `BAD_REQUEST`.
- `kind` is a name as `TYPE` gives it; empty selects every kind.

### Hashes

| Code | Command   | Arguments                    | Response on success                          |
|------|-----------|------------------------------|----------------------------------------------|
| 20   | `HSET`    | key, (field, value)...       | `OK` with u64: the number of new fields      |
| 21   | `HGET`    | key, field                   | `OK` with the value, or `NOT_FOUND`          |
| 22   | `HDEL`    | key, field...                | `OK` with u64: the number of fields removed  |
| 23   | `HLEN`    | key                          | `OK` with u64: the number of fields          |
| 24   | `HGETALL` | key                          | `OK` with (field, value)..., in no order     |
| 25   | `HINCRBY` | key, field, delta (i64)      | `OK` with i64: the new value                 |

`HINCRBY` treats the field as `INCR` treats a key.

### Lists

| Code | Command   | Arguments                    | Response on success                          |
|------|-----------|------------------------------|----------------------------------------------|
| 30   | `LPUSH`   | key, value...                | `OK` with u64: the new length                |
| 31   | `RPUSH`   | key, value...                | `OK` with u64: the new length                |
| 32   | `LPOP`    | key, count (u64)             | `OK` with up to count values from the head   |
| 33   | `RPOP`    | key, count (u64)             | `OK` with up to count values from the tail, the last first |
| 34   | `LLEN`    | key                          | `OK` with u64: the length                    |
| 35   | `LRANGE`  | key, start (i64), stop (i64) | `OK` with the values from start to stop      |
| 36   | `LTRIM`   | key, start (i64), stop (i64) | `OK`; only the values from start to stop stay |

- `LPUSH` adds the values one by one, so `LPUSH a b` leaves `b` at the head.
- Indexes start at 0 at the head; a negative index counts from the tail, -1
  being the last value. Both ends are included, an index past the end is
  clamped, and a start after the stop selects nothing.
- `count` of `LPOP` and `RPOP` is at least 1.

### Sets

| Code | Command     | Arguments                  | Response on success                          |
|------|-------------|----------------------------|----------------------------------------------|
| 40   | `SADD`      | key, member...             | `OK` with u64: the number of new members     |
| 41   | `SREM`      | key, member...             | `OK` with u64: the number of members removed |
| 42   | `SISMEMBER` | key, member                | `OK` with u64: 1 or 0                        |
| 43   | `SCARD`     | key                        | `OK` with u64: the number of members         |
| 44   | `SMEMBERS`  | key                        | `OK` with the members, in no order           |

### Sorted sets

| Code | Command         | Arguments                                | Response on success                  |
|------|-----------------|------------------------------------------|--------------------------------------|
| 50   | `ZADD`          | key, (member, score f64)...              | `OK` with u64: the number of new members |
| 51   | `ZREM`          | key, member...                           | `OK` with u64: the number removed    |
| 52   | `ZSCORE`        | key, member                              | `OK` with f64, or `NOT_FOUND`        |
| 53   | `ZINCRBY`       | key, member, delta (f64)                 | `OK` with f64: the new score         |
| 54   | `ZCARD`         | key                                      | `OK` with u64: the number of members |
| 55   | `ZRANK`         | key, member, flags                       | `OK` with u64: the rank, or `NOT_FOUND` |
| 56   | `ZRANGE`        | key, start (i64), stop (i64), flags      | `OK` with (member, score)...         |
| 57   | `ZRANGEBYSCORE` | key, min (f64), max (f64), flags, offset (u64), count (u64) | `OK` with (member, score)... |

- Members are ordered by score, and members with equal scores by their bytes.
  A rank is the number of members before.
- `flags`: bit 0 is `REV`, count from the highest score. For `ZRANGEBYSCORE`
  only, bit 1 excludes `min` and bit 2 excludes `max`. With `REV`, `min` is
  still the lower bound.
- `ZRANGE` takes ranks as `LRANGE` takes indexes.
- `ZRANGEBYSCORE` skips `offset` members of the range and returns at most
  `count` of the rest, all of them if `count` is 0.
- Scores may be infinite but not NaN: a NaN score or bound is a `BAD_REQUEST`.
  `ZADD` with a NaN changes nothing, and `ZINCRBY` whose sum would be NaN, such
  as +inf plus -inf, is a `BAD_REQUEST`.

### Publish/subscribe

| Code | Command       | Arguments          | Response on success                          |
|------|---------------|--------------------|----------------------------------------------|
| 60   | `SUBSCRIBE`   | channel...         | `OK` with u64: the channels subscribed to now |
| 61   | `UNSUBSCRIBE` | [channel...]       | `OK` with u64: the channels left             |
| 62   | `PUBLISH`     | channel, message   | `OK` with u64: the connections it was queued for |

- Subscriptions belong to the connection and end with it. `UNSUBSCRIBE`
  without channels removes all of them. A subscribed connection still runs
  any other command.
- A message comes in a push frame: id 0, kind 0 (`MESSAGE`), and the
  arguments channel and message. A push frame may arrive between any two
  responses, even before the response to the `SUBSCRIBE` that caused it. A
  client tells it from a response by its id, and skips push kinds it does not
  know.
- Each subscriber gets messages in the order they were published. Nothing is
  stored: a message reaches the connections subscribed when it is published.
- Messages for a subscriber wait in the server until the connection takes
  them. When more is waiting than the server allows, 8 MiB by default, the
  server closes that connection; one message always fits, however large. So a
  slow subscriber never holds up a publisher.
- Channels are not keys, and a channel and a key may share a name.

### EXEC

| Code | Command | Arguments                         | Response on success                     |
|------|---------|-----------------------------------|-----------------------------------------|
| 70   | `EXEC`  | (command u64, arguments)...       | `OK` with (status u64, arguments)...    |

- Each request in the batch is its command code as a u64, followed by one
  argument that holds the arguments of that command, encoded as in a frame of
  its own. A batch holds 1 to 512 requests, which is 1024 arguments.
- The response holds, for each request in order, its status as a u64 and one
  argument with the arguments of its response.
- No other command runs between the requests of a batch, and their changes
  reach the journal as one record: after a crash, all of them are there or
  none.
- There is no rollback. A request that fails, for example with `WRONG_TYPE`,
  gets its error in its slot and the others still run.
- If any request is malformed, unknown or invalid, the whole `EXEC` gets
  `BAD_REQUEST` or `UNKNOWN_COMMAND` with a message that names it, such as
  `EXEC request 2: key must be 1 to 65535 bytes long`, and nothing runs.
  `EXEC`, `SUBSCRIBE`, `UNSUBSCRIBE` and `PUBLISH` cannot be part of a batch.
- The elements of all responses together are at most 64 MiB. A read past that
  gets `BAD_REQUEST` in its slot, and a `LPOP` or `RPOP` past it takes nothing
  off.
- `UNAVAILABLE` for the whole `EXEC` means the server could not keep the
  changes, and the batch may or may not have run.

### AUTH

| Code | Command | Arguments | Response on success |
|------|---------|-----------|---------------------|
| 80   | `AUTH`  | password  | `OK`                |

- The password is 1 to 1024 bytes. A server without a password accepts any.
- Until a correct `AUTH`, a server with a password answers every other command
  with `UNAUTHORIZED` and closes the connection if `length` is over 4096.
- A failed `AUTH` gets an error status, then the server closes the connection.
  It also does so if the password does not come in time, 5 seconds after
  connecting by default.
- `AUTH` cannot be part of `EXEC`.
- With TLS, the `GLBX` handshake comes after the TLS handshake. TLS and plain
  connections do not share a port.

### INFO

| Code | Command | Arguments | Response on success       |
|------|---------|-----------|---------------------------|
| 81   | `INFO`  | none      | `OK` with (name, value)... |

Names and values are text, such as `keys` and `42`. Later versions may add
names, so clients skip those they do not know. `INFO` works while the server
answers everything else with `UNAVAILABLE`; `journal_error` then says why. It
cannot be part of `EXEC`.

### Kinds of value

- A key holds one kind of value. Any command but `SET`, `DEL`, `EXISTS`, the
  TTL commands, `TYPE` and `SCAN` on a key of another kind gives `WRONG_TYPE`
  and changes nothing.
- A missing key reads as an empty collection: counts are 0, lists are empty,
  and `HGET`, `ZSCORE` and `ZRANK` give `NOT_FOUND`.
- A command that adds to an existing key keeps its TTL. Removing the last
  element deletes the key.
- A command whose response would hold more than 64 MiB of elements gives
  `BAD_REQUEST` and changes nothing; ask for a smaller range.

## Statuses

| Code | Status            | Arguments     |
|------|-------------------|---------------|
| 0    | `OK`              | see above     |
| 1    | `NOT_FOUND`       | none          |
| 2    | `BAD_REQUEST`     | error message |
| 3    | `UNKNOWN_COMMAND` | error message |
| 4    | `UNAVAILABLE`     | error message |
| 5    | `WRONG_TYPE`      | error message |
| 6    | `UNAUTHORIZED`    | error message |
| 7    | `OUT_OF_MEMORY`   | error message |

## Errors

If the frame boundaries are intact but the contents are wrong, the server
answers with an error status and the connection stays usable. If `length` is out
of range, the frame is cut short or `id` is 0, the server closes the connection.
A response that would not fit into a frame is replaced by `BAD_REQUEST`.
A subscriber whose messages pile up past the server's limit is disconnected.

`UNAVAILABLE` means the server could not run the command. A server whose
journal has failed answers every command this way until it is restarted, since
its memory may hold changes that are not on the disk.

`OUT_OF_MEMORY` means the server has a memory limit and no room for what the
command adds. The command changed nothing. Reads, deletions and TTL commands
still work.

## Compatibility

v0.0.1 servers know commands 1 to 5 and answer `SET` with a plain `OK` without
arguments; clients should treat that as "stored". They reject `SET` with `ttl`
and `flags` as `BAD_REQUEST` and commands 6 to 9 as `UNKNOWN_COMMAND`.

v0.0.3 and older servers answer commands 10 to 57 with `UNKNOWN_COMMAND` and
never send `WRONG_TYPE`.

v0.0.4 and older servers answer commands 60 to 62 and 70 with
`UNKNOWN_COMMAND` and never send push frames.

v0.0.5 and older servers answer AUTH and INFO with `UNKNOWN_COMMAND`.
