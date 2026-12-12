#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

VERSION="0.1.0-alpha.2"
BASE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
BIN="/usr/local/bin/netbridge"
CONF="/etc/netbridge"
UNIT="/etc/systemd/system/netbridge.service"

die() {
    echo "ERROR: $*" >&2
    exit 1
}

if [[ "${1:-}" == "--help" || "${1:-}" == "-h" ]]; then
    cat <<'HELP'
NetBridge Pro Installer

Usage: netbridge.sh [command]

Commands:
  menu             Open installation menu
  install-iran     Install Iran server
  install-foreign  Install foreign client
  status           Show service status
  validate         Validate installed configuration
  --help           Show this help

Installation commands require Linux, root and systemd.
HELP
    exit 0
fi

[[ $EUID -eq 0 ]] || die "Run with sudo"

command -v systemctl >/dev/null || die "systemd required"

case "$(uname -m)" in
    x86_64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) die "Unsupported architecture" ;;
esac

SOURCE="$BASE/netbridge-linux-$ARCH"

install_binary() {
    [[ -f "$SOURCE" ]] || die "Binary not found: $SOURCE"
    install -m 755 "$SOURCE" "$BIN"
}

check_new_install() {
    [[ ! -e "$CONF" ]] || die "Configuration already exists"
    [[ ! -e "$UNIT" ]] || die "Service already exists"
    [[ ! -e "$BIN" ]] || die "Binary already exists"
}

install_service() {
    local role="$1"

    cat > "$UNIT" <<EOF
[Unit]
Description=NetBridge Pro Reverse Tunnel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=$BIN $role --config $CONF/config.json
Restart=on-failure
RestartSec=3
DynamicUser=no
User=netbridge
Group=netbridge
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
LimitNOFILE=65536
UMask=0077

[Install]
WantedBy=multi-user.target
EOF

    systemctl daemon-reload
    systemctl enable --now netbridge.service
}

copy_config() {
    local source="$1"

    for file in ca.crt node.crt node.key config.json; do
        [[ -f "$source/$file" ]] || die "Missing $file"
        [[ ! -L "$source/$file" ]] || die "Symlink rejected"
    done

    getent group netbridge >/dev/null || groupadd --system netbridge

    if ! id netbridge >/dev/null 2>&1; then
        useradd --system \
            --gid netbridge \
            --no-create-home \
            --home-dir /nonexistent \
            --shell /usr/sbin/nologin \
            netbridge
    fi

    [[ "$(id -gn netbridge)" == "netbridge" ]] || die "Invalid service group"
    [[ "$(id -u netbridge)" != "0" ]] || die "Root service user rejected"

    install -d -m 750 -o root -g netbridge "$CONF"

    for file in ca.crt node.crt node.key config.json; do
        install -m 640 -o root -g netbridge \
            "$source/$file" "$CONF/$file"
    done
}

install_iran() (
    command -v flock >/dev/null || die "flock required"

    exec 9>/run/lock/netbridge-install.lock
    flock -n 9 || die "Another installation is running"

    check_new_install

    local started=0
    local success=0

    cleanup_iran_install() {
        local rc=$?
        trap - EXIT

        if [[ "$started" == 1 && "$success" == 0 ]]; then
            echo "Installation failed. Rolling back."

            systemctl disable --now netbridge.service \
                2>/dev/null || true

            rm -f -- "$UNIT" "$BIN"
            rm -rf -- "$CONF"

            systemctl daemon-reload || true

            echo "Generated deployment files preserved for recovery."
            echo "Review the installation error before retrying."
        fi

        exit "$rc"
    }

    trap cleanup_iran_install EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM

    read -rp "Iran public IP: " SERVER_IP
    read -rp "Tunnel Port [443]: " TUNNEL
    read -rp "Public Port [9090]: " CONFIG_PORT
    read -rp "Foreign Target Port [same as public]: " TARGET_PORT
    read -rp "Runtime Mode [mux/legacy, default mux]: " MODE

    TUNNEL="${TUNNEL:-443}"
    CONFIG_PORT="${CONFIG_PORT:-9090}"
    TARGET_PORT="${TARGET_PORT:-$CONFIG_PORT}"
    MODE="${MODE:-mux}"

    case "$MODE" in
        mux|legacy) ;;
        *) die "Invalid runtime mode" ;;
    esac

    [[ "$TARGET_PORT" =~ ^[1-9][0-9]{0,4}$ ]] ||
        die "Invalid target port"

    (( TARGET_PORT <= 65535 )) ||
        die "Invalid target port"

    for port in "$TUNNEL" "$CONFIG_PORT"; do
        [[ "$port" =~ ^[1-9][0-9]{0,4}$ ]] || die "Invalid port"
        (( port <= 65535 )) || die "Invalid port"

        if [[ -n "$(ss -H -lnt "sport = :$port")" ]]; then
            die "Port $port is already in use"
        fi
    done

    [[ "$TUNNEL" != "$CONFIG_PORT" ]] || die "Ports must be different"

    LISTEN="$CONFIG_PORT"
    TARGET="$TARGET_PORT"

    local output="/root/netbridge-deployment-$(date +%Y%m%d-%H%M%S)"

    [[ -f "$SOURCE" ]] || die "Binary not found"
    [[ ! -L "$SOURCE" ]] || die "Binary symlink rejected"

    "$SOURCE" init \
        --server-ip "$SERVER_IP" \
        --tunnel-port "$TUNNEL" \
        --listen-port "$LISTEN" \
        --target-port "$TARGET" \
        --mode "$MODE" \
        --output "$output"

    check_new_install

    started=1

    install_binary
    copy_config "$output/iran"

    "$BIN" validate-mvp --config "$CONF/config.json"

    install_service server

    sleep 3

    systemctl is-active --quiet netbridge.service ||
        die "Iran service failed to start"

    tar -C "$output" -czf "$output/foreign-client.tar.gz" foreign
    chmod 600 "$output/foreign-client.tar.gz"

    success=1

    echo
    echo "Iran server installed."
    echo "Runtime mode: $MODE"
    echo "Tunnel port: $TUNNEL"
    echo "Public port: $LISTEN"
    echo "Foreign target port: $TARGET"
    echo "Foreign client package:"
    echo "$output/foreign-client.tar.gz"
    echo "Transfer this package securely to the foreign server."
    echo "Keep it confidential."
)

install_foreign() (
    command -v flock >/dev/null || die "flock required"

    exec 9>/run/lock/netbridge-install.lock
    flock -n 9 || die "Another installation is running"

    check_new_install

    local package="$BASE/foreign-client.tar.gz"
    local work
    local started=0
    local success=0

    [[ -f "$package" ]] || die "Client package not found"
    [[ ! -L "$package" ]] || die "Package symlink rejected"

    command -v python3 >/dev/null || die "Python3 required"

    work=$(mktemp -d /root/netbridge-import.XXXXXXXX)

    cleanup_import() {
        if [[ "$started" == 1 && "$success" == 0 ]]; then
            echo "Installation failed. Rolling back."
            systemctl disable --now netbridge.service 2>/dev/null || true
            rm -f "$UNIT" "$BIN"
            rm -rf -- "$CONF"
            systemctl daemon-reload || true
        fi

        rm -rf -- "$work"
    }

    trap cleanup_import EXIT

    python3 - "$package" "$work" <<'PY'
import sys
import json
import tarfile
from pathlib import Path

package, work = sys.argv[1:]
allowed = {
    "foreign/config.json",
    "foreign/ca.crt",
    "foreign/node.crt",
    "foreign/node.key",
}

seen = set()

with tarfile.open(package, "r:gz") as archive:
    for member in archive:
        name = member.name.rstrip("/")

        if name == "foreign" and member.isdir():
            continue

        if (
            name not in allowed
            or not member.isfile()
            or name in seen
            or member.size > 1048576
        ):
            raise SystemExit("Invalid client package")

        seen.add(name)

        destination = Path(work) / name
        destination.parent.mkdir(mode=0o700, exist_ok=True)

        with destination.open("xb") as output:
            output.write(archive.extractfile(member).read())

        destination.chmod(0o600)

if seen != allowed:
    raise SystemExit("Incomplete client package")

config = json.loads(
    (Path(work) / "foreign/config.json").read_text()
)

if config.get("role") != "client":
    raise SystemExit("Invalid client role")

if len(config.get("mappings", [])) != 1:
    raise SystemExit("Single mapping required")

print("[OK] Client package imported")
print("Iran endpoint:", config["remote"])
print("Config target:", config["mappings"][0]["target"])
PY

    started=1

    install_binary
    copy_config "$work/foreign"

    "$BIN" validate-mvp --config "$CONF/config.json"

    install_service client

    sleep 3

    systemctl is-active --quiet netbridge.service ||
        die "Client service failed to start"

    success=1

    echo
    echo "[OK] Foreign client installed"
    echo "[OK] Service running"
    echo "Use Tunnel Status to inspect the service."
)

backup_config() {
    [[ -d "$CONF" ]] || die "Not installed"

    local output="/root/netbridge-backup-$(date +%Y%m%d-%H%M%S).tar.gz"

    tar -C /etc -czf "$output" netbridge
    chmod 600 "$output"

    echo "Backup: $output"
}

uninstall() {
    read -rp "Type REMOVE to uninstall: " answer
    [[ "$answer" == "REMOVE" ]] || return 0

    if [[ -d "$CONF" ]]; then
        backup_config
    fi

    systemctl disable --now netbridge.service 2>/dev/null || true
    rm -f "$UNIT" "$BIN"
    rm -rf -- "$CONF"
    systemctl daemon-reload

    echo "NetBridge removed."
}

show_ports() {
    [[ -f "$CONF/config.json" ]] || die "Not installed"

    echo
    echo "=== CURRENT PORT MAPPINGS ==="
    grep -E '"(role|listen|remote|target|protocol|name)"' \
        "$CONF/config.json" || true
}

change_public_port() {
    local cfg="$CONF/config.json"
    local old new backup temp count

    [[ -f "$cfg" ]] || die "Not installed"

    if ! grep -Eq '"role"[[:space:]]*:[[:space:]]*"server"' "$cfg"; then
        echo "This option is available on Iran server only."
        return 0
    fi

    count=$(grep -c '"listen"' "$cfg" || true)

    if [[ "$count" != "2" ]]; then
        echo "Only single-mapping configuration is supported."
        return 0
    fi

    old=$(sed -nE 's/^[[:space:]]*"listen":[[:space:]]*":([0-9]+)".*/\1/p' "$cfg" | tail -n 1)

    if [[ ! "$old" =~ ^[0-9]+$ ]]; then
        echo "Cannot identify current public port."
        return 0
    fi

    echo "Current public port: $old"
    read -rp "New public port: " new

    if [[ ! "$new" =~ ^[1-9][0-9]{0,4}$ ]]; then
        echo "Invalid port."
        return 0
    fi

    if (( new > 65535 )); then
        echo "Invalid port."
        return 0
    fi

    if [[ "$new" == "$old" ]]; then
        echo "Port is unchanged."
        return 0
    fi

    if [[ -n "$(ss -H -lnt "sport = :$new")" ]]; then
        echo "Port $new is already in use."
        return 0
    fi

    backup=$(mktemp /root/netbridge-config-backup.XXXXXXXX)
    cp -a "$cfg" "$backup"

    temp=$(mktemp "$CONF/.config.XXXXXXXX")
    cp -a "$cfg" "$temp"

    sed -i "s/\"listen\": \":$old\"/\"listen\": \":$new\"/" "$temp"

    if ! grep -q "\"listen\": \":$new\"" "$temp" ||
       ! "$BIN" validate-mvp --config "$temp"; then
        rm -f "$temp"
        echo "Validation failed. Configuration unchanged."
        return 0
    fi

    chown --reference="$cfg" "$temp"
    chmod --reference="$cfg" "$temp"

    mv -f "$temp" "$cfg"

    if systemctl restart netbridge.service; then
        sleep 2

        if systemctl is-active --quiet netbridge.service &&
           ss -H -lntp "sport = :$new" | grep -q netbridge; then
            echo "[OK] Public port changed: $old -> $new"
            echo "Backup: $backup"
            return 0
        fi
    fi

    echo "Change failed. Restoring previous configuration."

    cp -a "$backup" "$cfg"

    if systemctl restart netbridge.service; then
        echo "Previous configuration restored."
    else
        echo "ERROR: Restart failed after rollback."
        echo "Backup: $backup"
    fi
}

manage_ports() {
    while true; do
        echo
        echo "=== PORT MANAGEMENT ==="
        echo "1. Show Current Ports"
        echo "2. Change Public Port"
        echo "0. Back"
        read -rp "Select option: " option

        case "$option" in
            1) show_ports ;;
            2) change_public_port ;;
            0) return 0 ;;
            *) echo "Invalid option" ;;
        esac
    done
}

# Stable command interface for management frontends.
if (( $# > 1 )); then
    die "Unexpected command arguments"
fi

case "${1:-menu}" in
    install-iran)
        install_iran
        exit $?
        ;;
    install-foreign)
        install_foreign
        exit $?
        ;;
    status)
        systemctl status netbridge.service --no-pager
        exit $?
        ;;
    validate)
        [[ -x "$BIN" ]] || die "NetBridge is not installed"
        [[ -f "$CONF/config.json" ]] || die "Configuration not found"
        "$BIN" validate-mvp --config "$CONF/config.json"
        exit $?
        ;;
    menu)
        ;;
    *)
        die "Unknown management command"
        ;;
esac

while true; do
    echo
    echo "======================================"
    echo "       NetBridge Pro $VERSION"
    echo "======================================"
    echo " 1. Install Iran Server"
    echo " 2. Install Foreign Client"
    echo " 3. Tunnel Status"
    echo " 4. Live Logs"
    echo " 5. Restart Tunnel"
    echo " 6. Stop Tunnel"
    echo " 7. Start Tunnel"
    echo " 8. Backup Configuration"
    echo " 9. Uninstall"
    echo "10. Manage Port Mappings"
    echo " 0. Exit"
    echo "======================================"

    read -rp "Select option: " choice

    case "$choice" in
        1) install_iran ;;
        2) install_foreign ;;
        3) systemctl status netbridge --no-pager || true ;;
        4) journalctl -u netbridge -n 50 -f || true ;;
        5) systemctl restart netbridge ;;
        6) systemctl stop netbridge ;;
        7) systemctl start netbridge ;;
        8) backup_config ;;
        9) uninstall ;;
        10) manage_ports ;;
        0) exit 0 ;;
        *) echo "Invalid option" ;;
    esac
done
