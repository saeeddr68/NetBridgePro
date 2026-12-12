# NetBridge Pro Security Architecture

Status: PKI foundation implementation.

## Cryptographic standards

- X.509 certificates.
- ECDSA P-256 keys.
- ECDSA with SHA-256 signatures.
- Cryptographically random positive serial numbers.
- Private root CA.
- Independent node identities.
- CA lifetime: 1825 days.
- Node lifetime: 90 days.

## Certificate restrictions

- Root CA cannot issue subordinate CAs.
- Node certificates cannot act as CAs.
- Server and client extended key usages are separated.
- Server certificates require DNS or IP SANs.
- Wildcard DNS names are rejected.
- Node expiry cannot exceed CA expiry.

## Private key policy

- Never commit private keys to Git.
- Never print private keys in logs.
- Keep the root CA key offline.
- Do not distribute the CA private key to tunnel nodes.
- Linux private key files must use restrictive permissions.

## Pending implementation

- Secure persistent CA storage.
- Certificate export and import.
- Certificate renewal and revocation.
- TLS 1.3 transport.
- Mutual TLS authentication.
- Explicit peer identity authorization.
- Handshake deadlines.
- Application-level replay protection where required.
- Integration and deployment tests.
## TLS transport foundation

- TLS 1.3 required.
- Private CA trust store.
- Server hostname verification.
- Mutual certificate verification.
- ALPN: netbridge/1.
- Session resumption disabled.
- Default handshake timeout: 10 seconds.
- Failed handshakes close the underlying connection.
- Local encrypted NBP/1 frame round-trip test.
- Explicit peer identity authorization remains pending.
- Application-level replay controls remain pending.
- Production certificate storage remains pending.

## Explicit peer authorization

- SHA-256 fingerprint of the complete leaf certificate.
- Immutable peer allowlist after construction.
- Empty allowlists rejected.
- Maximum 256 allowed certificates.
- Duplicate and malformed fingerprints rejected.
- Authorization runs inside TLS VerifyConnection.
- Standard certificate verification remains mandatory.
- Existing verification callbacks are preserved.
- Multiple fingerprints support certificate rotation.
- TLS configuration is cloned before modification.
- Runtime must apply authorization on both peers.
- Runtime configuration integration remains pending.
- Removing a fingerprint does not terminate existing sessions.

## Application replay protection foundation

- Cryptographically random 256-bit session identifiers.
- Strict hexadecimal session ID parsing.
- Thread-safe bounded replay cache.
- Default capacity: 4096 entries.
- Maximum capacity: 65536 entries.
- Default TTL: 5 minutes.
- Maximum TTL: 1 hour.
- Active entries are never evicted to admit new entries.
- Cache saturation rejects new identifiers.
- Expired entries are removed lazily.
- No permanent background goroutine.
- Duplicate detection is atomic.
- Cache is process-local and non-persistent.
- Expired identifiers may be accepted again.
- Session freshness and channel binding remain pending.
- Runtime control-message integration remains pending.
- Cache must only be used after peer authentication.
- TLS record replay protection remains the responsibility of TLS.
- Replay cache is not used for ordinary DATA frames.

## Managed connection lifecycle

- Configurable read and write operation deadlines.
- Configurable connection idle timeout.
- TCP keepalive and TCP_NODELAY configuration.
- Context cancellation interrupts blocked operations.
- Concurrent close protected by sync.Once.
- First close cause retained.
- Connection watcher termination observable.
- Remote disconnect handling.
- Bounded TLS close notification foundation.
- One lifecycle watcher per managed connection.
- Read or write errors terminate the managed connection.
- Caller retains connection ownership if construction fails.
- Graceful shutdown requires application writes to stop first.
- TLS graceful shutdown integration tests remain pending.
- Protocol GOAWAY and stream draining remain pending.
- Runtime heartbeat and reconnection remain pending.
- Race detector remains pending until a compatible toolchain is available.
