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
```

- `length` counts every byte after the length field, so it is at least 5.
- `id` is chosen by the client and copied into the response. `0` is reserved
  for server push messages and must not be used in requests.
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
| duration | a u64 number of milliseconds; clients round up, so a positive duration never becomes 0 |

## Limits

| What                | Limit                  |
|---------------------|------------------------|
| Key                 | 1 to 65535 bytes       |
| Value               | 64 MiB                 |
| Time to live        | 0 to 100 years         |
| Arguments per frame | 1024                   |
| `length`            | 65 MiB (68157440)      |

## Commands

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

### SET

`ttl` and `flags` are optional and go together: either both or neither.
Without them `SET` stores a value that does not expire.

- `ttl` is a duration; 0 means the key does not expire.
- `flags` is a u64 bit mask. Bit 0 is `NX`: store only if the key does not
  exist. Any other bit set is a `BAD_REQUEST`, so a server never silently
  ignores an option it does not know.

`SET` replaces the value and any TTL the key had. With `NX` and an existing
key, nothing changes and the response is 0.

### Time to live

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

A key repeated in `DEL` is removed once; in `EXISTS` it is counted each time.

## Statuses

| Code | Status            | Arguments     |
|------|-------------------|---------------|
| 0    | `OK`              | see above     |
| 1    | `NOT_FOUND`       | none          |
| 2    | `BAD_REQUEST`     | error message |
| 3    | `UNKNOWN_COMMAND` | error message |
| 4    | `UNAVAILABLE`     | error message |

## Errors

If the frame boundaries are intact but the contents are wrong, the server
answers with an error status and the connection stays usable. If `length` is out
of range, the frame is cut short or `id` is 0, the server closes the connection.

`UNAVAILABLE` means the server could not run the command. A server whose
journal has failed answers every command this way until it is restarted, since
its memory may hold changes that are not on the disk.

## Compatibility

v0.0.1 servers know commands 1 to 5 and answer `SET` with a plain `OK` without
arguments; clients should treat that as "stored". They reject `SET` with `ttl`
and `flags` as `BAD_REQUEST` and commands 6 to 9 as `UNKNOWN_COMMAND`.
