# NetBridge Pro - MVP Architecture

Target release: v0.1.0

## Product Goal

Build a usable, secure and extensible reverse tunnel
before implementing advanced features.

## Platform

- Core language: Go
- Installer and management: Bash
- Target operating system: Ubuntu
- Architectures: Linux AMD64 and ARM64
- Standalone executable
- Offline installation
- Systemd service management
- Independent of Xray and 3X-UI

## Network Topology

- Iran host acts as the central server.
- Foreign hosts act as clients.
- Foreign clients initiate connections to Iran.
- Multiple clients connect to one central server.
- Each client has an independent identity.
- Each client supports multiple port mappings.
- Client failures must be isolated.

## MVP Requirements

- TCP/TLS transport
- Mandatory mutual authentication
- Mandatory peer authorization
- Authenticated session establishment
- Multi-client registry
- TCP forwarding
- UDP forwarding
- IPv4 and IPv6
- Heartbeat
- Automatic reconnection
- Bounded resource usage
- Graceful shutdown
- Configuration validation
- Systemd integration
- Offline installation
- Configuration backup and restore

## Management Menu

01. Install Iran Server
02. Install Foreign Client
03. Add Remote Server
04. Remove Remote Server
05. Manage Port Mappings
06. List Connected Servers
07. Tunnel Status
08. Live Logs
09. Restart Service
10. Stop Service
11. Backup and Restore
12. Update NetBridge
13. Uninstall NetBridge
00. Exit

## Architecture Principles

- Separate transport from application logic.
- Keep security mandatory.
- Reject unauthorized peers.
- Restrict forwarding destinations.
- Isolate client sessions.
- Bound connections and memory.
- Preserve existing checkpoints.
- Never overwrite unrelated services.
- Test before deployment.

## Development Order

1. Review current configuration and protocol.
2. Complete mandatory security integration.
3. Implement transport abstraction.
4. Implement server and client runtime.
5. Implement multi-client registry.
6. Implement TCP forwarding.
7. Implement UDP forwarding.
8. Implement heartbeat and reconnect.
9. Implement resource limits.
10. Implement CLI management.
11. Implement Bash installer.
12. Test on Linux.
13. Publish MVP release.

## Future Versions

- QUIC transport
- Multiplexing
- Connection pooling
- WebSocket transport
- HTTP/2 and HTTP/3
- Alternative transport research
- Adaptive transport selection
- Load balancing
- Automatic failover
- Web management dashboard

## Release Gates

- Full regression tests
- Security integration tests
- Race detector tests
- Real TCP and UDP forwarding tests
- Multi-client isolation tests
- Linux AMD64 and ARM64 builds
- Real Ubuntu deployment tests
- Resource usage measurements
- Backup and rollback verification

## Current Baseline

Checkpoint: v0.0.9-lifecycle
Commit: 7c40692

Pending:
- TLS graceful shutdown integration
- Race detector toolchain
- Authenticated application sessions
- Runtime implementation

No production readiness claim is made.
