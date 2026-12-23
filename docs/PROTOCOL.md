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
- Numbers in responses are arguments of exactly 8 bytes (u64).

A client may send several requests without waiting for responses. The server
answers in request order.

## Limits

| What                | Limit                  |
|---------------------|------------------------|
| Key                 | 1 to 65535 bytes       |
| Value               | 64 MiB                 |
| Arguments per frame | 1024                   |
| `length`            | 65 MiB (68157440)      |

## Commands

| Code | Command  | Arguments  | Response on success                 |
|------|----------|------------|-------------------------------------|
| 1    | `PING`   | none       | `OK`                                |
| 2    | `GET`    | key        | `OK` with the value, or `NOT_FOUND` |
| 3    | `SET`    | key, value | `OK`                                |
| 4    | `DEL`    | key...     | `OK` with the number of keys removed |
| 5    | `EXISTS` | key...     | `OK` with the number of keys found  |

A key repeated in `EXISTS` is counted each time.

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
