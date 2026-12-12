# Changelog

## 0.0.1-dev
- Initial project structure.
- Windows development environment.
- Ubuntu deployment targets.

## 0.0.2-dev
- Added configuration module.
- Added configuration validation tests.
- Verified Linux cross compilation.

## 0.0.3-dev
- Added command-line interface.
- Added configuration validation command.
- Added example server configuration.
- Added automated CLI tests.
- Built Windows and Linux executables.

## 0.0.4-dev
- Added NBP/1 binary frame codec.
- Added protocol specification.
- Added payload and stream validation.
- Added malformed frame tests.
- Added fuzz testing.
- Verified Linux cross compilation.

## 0.0.5-dev
- Added private PKI foundation.
- Added ECDSA P-256 certificate generation.
- Added server and client identities.
- Added IPv4 and IPv6 SAN support.
- Added certificate validation tests.
- Added security architecture documentation.

## 0.0.6-dev
- Added TLS 1.3 transport.
- Added mutual certificate authentication.
- Added private CA and hostname verification.
- Added ALPN verification.
- Added handshake timeout.
- Added encrypted NBP/1 loopback tests.
- Added unauthorized connection rejection tests.

## 0.0.7-dev
- Added SHA-256 certificate fingerprints.
- Added immutable peer allowlists.
- Added certificate rotation overlap support.
- Added explicit TLS peer authorization.
- Added unauthorized peer rejection tests.
- Preserved existing TLS verification callbacks.

## 0.0.8-dev
- Added secure random 256-bit session identifiers.
- Added bounded thread-safe replay cache.
- Added expiration and lazy cleanup.
- Added concurrent replay rejection tests.
- Added capacity and saturation tests.
- Added performance benchmark.
- Improved security test coverage to 88.2 percent.
- Race detector remains pending.

## 0.0.9-dev
- Added managed connection lifecycle.
- Added configurable read and write deadlines.
- Added idle timeout management.
- Added TCP keepalive and TCP_NODELAY.
- Added context cancellation.
- Added concurrent close protection.
- Added connection watcher cleanup.
- Added basic shutdown support.
- Added lifecycle stress tests.
- Fixed remote disconnect test expectations.
- TLS graceful shutdown integration pending.
- Race detector pending.
