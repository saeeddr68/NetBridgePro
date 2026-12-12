# NetBridge Protocol NBP/1

Status: Draft implementation

## Header

All multibyte integers use big-endian encoding.

| Offset | Size | Field |
|--------|------|-------|
| 0 | 4 | Magic: NBP1 |
| 4 | 1 | Version: 1 |
| 5 | 1 | Frame type |
| 6 | 2 | Reserved flags |
| 8 | 4 | Stream ID |
| 12 | 4 | Payload length |

Header size: 16 bytes.
Maximum payload: 65536 bytes.
Reserved flags must be zero.

## Frame Types

1. HELLO
2. AUTH
3. OPEN
4. DATA
5. CLOSE
6. PING
7. PONG
8. ERROR
9. WINDOW_UPDATE
10. GOAWAY

## Stream Rules

Stream zero is reserved for connection control.
OPEN, DATA, CLOSE and WINDOW_UPDATE require nonzero IDs.
ERROR may refer to a connection or stream.

## Security

Framing does not provide encryption or authentication.
TLS and authentication will be implemented separately.

Malformed frames must terminate the affected connection.
Payload size must be checked before memory allocation.
Transport deadlines and resource limits are required.

Concurrent writers must serialize complete frames.

## Pending

- Authentication handshake
- Frame-specific payload schemas
- Stream lifecycle
- Stream ID allocation
- Flow control
- Multiplexing
- Connection deadlines
- TLS integration
- Runtime implementation