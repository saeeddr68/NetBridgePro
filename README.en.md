<div align="center">

# 🌐 NetBridge Pro

### Secure Native Tunnel Engine

![Version](https://img.shields.io/badge/Version-v.1.0.1-0891b2?style=for-the-badge)
![Platform](https://img.shields.io/badge/Platform-Linux-222222?style=for-the-badge)
![Status](https://img.shields.io/badge/Status-Pre--Release-orange?style=for-the-badge)

[Persian Documentation](README.md) |
[Download Release](https://github.com/saeeddr68/NetBridgePro/releases/tag/v.1.0.1)

</div>

## Overview

NetBridge Pro is a native Go tunnel engine with an
independent command-line management platform.

It provides authenticated server pairing, encrypted
TCP-TLS transport, multiplexing and port management.

## Quick Installation

Run as root on a supported Linux server.

```bash
bash <(curl -fsSL https://github.com/saeeddr68/NetBridgePro/releases/download/v.1.0.1/install.sh)
```

### Recommended verified installation

```bash
(
  set -e
  tmp="$(mktemp -d)"
  trap 'rm -rf -- "$tmp"' EXIT

  curl -fsSL \
    https://github.com/saeeddr68/NetBridgePro/releases/download/v.1.0.1/install.sh \
    -o "$tmp/install.sh"

  echo "5c181aba87f0e94384b4a8f91dc97477070363fdd8e594c17483d6401c8933c1  $tmp/install.sh" |
    sha256sum -c -

  bash "$tmp/install.sh"
)
```

Use the same installer on both servers.

Existing installations should use the appropriate
management or update workflow.

## Management Menu

```bash
netbridge menu
```

## Features

| Feature | Description |
| --- | --- |
| Native Core | Independent Go tunnel engine |
| Embedded Core | Core included in the manager |
| TCP-TLS | Encrypted transport |
| Multiplexing | Multiple logical streams |
| Secure Pairing | Authenticated enrollment |
| MultiPort | Multiple forwarding mappings |
| Port Management | Add, edit and remove mappings |
| Live Control | Authenticated control channel |
| Live Monitoring | Runtime information |
| Complete Uninstall | NetBridge-owned resource cleanup |
| Signed Releases | Ed25519 manifest verification |

## Architecture

```mermaid
flowchart LR
    U[Users] --> I[Server Role]
    I <-->|TCP-TLS MUX| F[Client Role]
    F --> S[Target Service]
```

## Setup

### Server Role

1. Install NetBridge Pro.
2. Open the management menu.
3. Select Server.
4. Configure tunnel and public ports.
5. Generate a pairing key.

### Client Role

1. Install NetBridge Pro.
2. Open the management menu.
3. Select Client.
4. Enter the pairing key.
5. Complete enrollment and verify tunnel health.

Keep pairing credentials private.

## Requirements

- Linux with systemd.
- AMD64 or ARM64 architecture.
- Root privileges for installation.
- Bash, curl, OpenSSL, Python 3 and standard utilities.

Ubuntu AMD64 runtime validation has been performed.
Native ARM64 runtime validation remains pending.

## Security

Release manifests are signed with Ed25519.
Artifact integrity is verified using SHA256.

Never publish private keys, live configurations,
server credentials or pairing tokens.

## Release Status

Version v.1.0.1 is a public pre-release.

Validated:

- Windows regression and build checks.
- AMD64 and ARM64 compilation.
- Signed release asset verification.
- Linux AMD64 installation checks.
- Two-server pairing and port management.
- Complete uninstall checks.
- Public installer download and checksum verification.

Pending:

- Full public installer execution.
- Full Linux regression execution.
- Native ARM64 runtime validation.
- End-to-end traffic validation.
- Core version metadata alignment.

## Copyright

Copyright (c) 2026 saeeddr68, for original contributions
owned by the project owner.

Public source visibility does not grant an open-source
license. Third-party rights and applicable license terms
remain unaffected.

[Download v.1.0.1](https://github.com/saeeddr68/NetBridgePro/releases/tag/v.1.0.1)
