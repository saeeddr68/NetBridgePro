#!/bin/bash
# NetBridge Manager - install/manage a reverse tunnel between two servers
# (e.g. Iran server <-> foreign server). Pure Python core, no external binaries.

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; CYAN='\033[0;36m'
DIM='\033[2m'; BOLD='\033[1m'; NC='\033[0m'
if [ ! -t 1 ] || [ "${TERM:-dumb}" = dumb ] || [ -n "${NO_COLOR+x}" ]; then
    RED='' GREEN='' YELLOW='' CYAN='' DIM='' BOLD='' NC=''
fi

APP="netbridge"
CORE_DIR="/usr/local/lib/${APP}"
CORE="${CORE_DIR}/core.py"
CONFIG_DIR="/etc/${APP}"
TLS_DIR="${CONFIG_DIR}/tls"
CORE_VERSION="1.0.0"

LABEL=""; SERVICE_NAME=""; SERVICE_FILE=""; CONFIG=""
PSK=""; PROFILE_ID="default"; TRANSPORT="tcp"
PORT=""; SERVER_IP=""; SERVER_PORT=""; POOL="8"
CERT_FILE=""; KEY_FILE=""; TLS_FP=""
PORTS=()

info()  { printf '  %s\n' "$*"; }
ok()    { printf '%b  OK%b  %s\n' "$GREEN" "$NC" "$*"; }
warn()  { printf '%b  !%b  %s\n' "$YELLOW" "$NC" "$*"; }
step()  { printf '\n%b  %s%b\n' "$BOLD" "$*" "$NC"; }
error() { printf '%b  Error:%b %s\n' "$RED" "$NC" "$*" >&2; exit 1; }
hr()    { printf '\n%b  %s%b\n\n' "$BOLD" "$*" "$NC"; }

# ------------------------------------------------------------------ dependencies
install_packages() {
    local -a apt=() rpm=() apk=() pac=()
    local mode=apt arg
    for arg in "$@"; do
        if [ "$arg" = "--" ]; then
            case "$mode" in apt) mode=rpm ;; rpm) mode=apk ;; apk) mode=pac ;; esac
            continue
        fi
        case "$mode" in apt) apt+=("$arg") ;; rpm) rpm+=("$arg") ;; apk) apk+=("$arg") ;; pac) pac+=("$arg") ;; esac
    done
    if   command -v apt-get >/dev/null 2>&1; then apt-get update -qq >/dev/null 2>&1; DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "${apt[@]}" >/dev/null 2>&1
    elif command -v dnf     >/dev/null 2>&1; then dnf install -y -q "${rpm[@]}" >/dev/null 2>&1
    elif command -v yum     >/dev/null 2>&1; then yum install -y -q "${rpm[@]}" >/dev/null 2>&1
    elif command -v zypper  >/dev/null 2>&1; then zypper --non-interactive install "${rpm[@]}" >/dev/null 2>&1
    elif command -v apk     >/dev/null 2>&1; then apk add --no-cache "${apk[@]}" >/dev/null 2>&1
    elif command -v pacman  >/dev/null 2>&1; then pacman -Sy --noconfirm --needed "${pac[@]}" >/dev/null 2>&1
    else return 1; fi
}

ensure_runtime_dependencies() {
    local missing=0 cmd
    for cmd in python3 openssl ss; do command -v "$cmd" >/dev/null 2>&1 || missing=1; done
    if [ "$missing" -eq 1 ]; then
        info "Installing required packages (python3, openssl, iproute2)..."
        install_packages python3 openssl iproute2 -- python3 openssl iproute -- python3 openssl iproute2 -- python3 openssl iproute2 || true
    fi
    command -v python3 >/dev/null 2>&1 || error "python3 is required and could not be installed."
    python3 -c 'import sys; sys.exit(0 if sys.version_info >= (3,8) else 1)' || error "Python 3.8 or newer is required."
    command -v systemctl >/dev/null 2>&1 || error "systemd (systemctl) is required."
    command -v openssl >/dev/null 2>&1 || warn "openssl missing: the TLS transport and PSK generation will not work."
    install_core_if_missing
}

# ------------------------------------------------------------------ embedded core
install_core() {
    mkdir -p "$CORE_DIR"
    cat > "${CORE}.new" << 'PYEOF'
#!/usr/bin/env python3
"""NetBridge core - reverse tunnel between two servers (pure Python, stdlib only).

server mode : listens for tunnel connections AND exposes the mapped public ports.
client mode : dials the server, keeps a pool of authenticated idle connections,
              and connects each request to 127.0.0.1:<target> on its own machine.
Transports  : tcp | tls   (map types: tcp | udp)
Auth        : mutual HMAC-SHA256 challenge/response using the shared PSK.
"""
import argparse, asyncio, collections, hashlib, hmac, json, logging, os
import socket, ssl, struct, sys, time

VERSION = "1.0.0"
log = logging.getLogger("netbridge")

BUF = 65536
IDLE_PING = 10        # server pings idle pool connections every N sec
CLIENT_DEAD = 35      # client reconnects if nothing is heard for N sec
UDP_IDLE = 60         # UDP session idle timeout
MAX_IDLE = 256
CMD_PING, CMD_TCP, CMD_UDP = 0, 1, 2
NETERR = (OSError, ssl.SSLError, asyncio.IncompleteReadError, asyncio.TimeoutError)


def tune(w):
    s = w.get_extra_info("socket")
    if s is None:
        return
    try:
        s.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        s.setsockopt(socket.SOL_SOCKET, socket.SO_KEEPALIVE, 1)
        if hasattr(socket, "TCP_KEEPIDLE"):
            s.setsockopt(socket.IPPROTO_TCP, socket.TCP_KEEPIDLE, 30)
            s.setsockopt(socket.IPPROTO_TCP, socket.TCP_KEEPINTVL, 10)
            s.setsockopt(socket.IPPROTO_TCP, socket.TCP_KEEPCNT, 4)
    except OSError:
        pass


def close(w):
    try:
        w.close()
    except Exception:
        pass


def split_addr(a):
    host, port = a.rsplit(":", 1)
    return host.strip("[]"), int(port)


FRAME = 32768


async def to_tunnel(r, tw):
    """raw stream -> framed tunnel. A zero-length frame means EOF."""
    try:
        while True:
            d = await r.read(FRAME)
            if not d:
                tw.write(b"\x00\x00")
                await tw.drain()
                return True
            tw.write(struct.pack(">H", len(d)) + d)
            await tw.drain()
    except NETERR:
        return None


async def from_tunnel(tr, w):
    """framed tunnel -> raw stream."""
    try:
        while True:
            n = struct.unpack(">H", await tr.readexactly(2))[0]
            if n == 0:
                try:
                    if w.can_write_eof():
                        w.write_eof()
                except Exception:
                    pass
                return True
            w.write(await tr.readexactly(n))
            await w.drain()
    except NETERR:
        return None


async def relay(r, w, tr, tw):
    """Bridge a raw connection (r, w) with a tunnel connection (tr, tw)."""
    t1 = asyncio.ensure_future(to_tunnel(r, tw))
    t2 = asyncio.ensure_future(from_tunnel(tr, w))
    try:
        done, pending = await asyncio.wait({t1, t2}, return_when=asyncio.FIRST_COMPLETED)
        if pending and all(t.result() is True for t in done):
            await asyncio.wait(pending)
    finally:
        for t in (t1, t2):
            t.cancel()
        close(w)
        close(tw)


def mac(psk, tag, nonce_s, nonce_c, pid):
    return hmac.new(psk, tag + nonce_s + nonce_c + pid, hashlib.sha256).digest()


class Conn:
    def __init__(self, r, w):
        self.r, self.w = r, w
        self.fut = asyncio.get_running_loop().create_future()

    def release(self):
        close(self.w)
        if not self.fut.done():
            self.fut.set_result(None)


# ----------------------------------------------------------------------------- server
class UdpSession:
    __slots__ = ("w", "pending", "last", "task")

    def __init__(self):
        self.w, self.pending, self.last, self.task = None, [], time.time(), None


class UdpFront(asyncio.DatagramProtocol):
    def __init__(self, server, target):
        self.server, self.target, self.sessions, self.t = server, target, {}, None

    def connection_made(self, t):
        self.t = t

    def datagram_received(self, data, addr):
        s = self.sessions.get(addr)
        if s is None:
            if len(self.sessions) >= 512:
                return
            s = self.sessions[addr] = UdpSession()
            s.task = asyncio.ensure_future(self.run(s, addr))
        s.last = time.time()
        if s.w is None:
            if len(s.pending) < 64:
                s.pending.append(data)
        else:
            s.w.write(struct.pack(">H", len(data)) + data)

    async def run(self, s, addr):
        c = None
        try:
            c = await self.server.open_session(CMD_UDP, self.target)
            if c is None:
                return
            s.w = c.w
            for d in s.pending:
                c.w.write(struct.pack(">H", len(d)) + d)
            s.pending = []
            while True:
                n = struct.unpack(">H", await c.r.readexactly(2))[0]
                d = await c.r.readexactly(n)
                s.last = time.time()
                self.t.sendto(d, addr)
        except (NETERR + (asyncio.CancelledError,)):
            pass
        finally:
            self.sessions.pop(addr, None)
            if c:
                c.release()

    async def reaper(self):
        while True:
            await asyncio.sleep(10)
            now = time.time()
            for s in list(self.sessions.values()):
                if now - s.last > UDP_IDLE and s.task:
                    s.task.cancel()


class Server:
    def __init__(self, cfg):
        self.cfg = cfg
        self.psk = cfg["psk"].encode()
        self.pid = str(cfg.get("profile_id", "default")).encode()
        self.idle = collections.deque()
        self.cond = asyncio.Condition()

    async def on_tunnel(self, r, w):
        tune(w)
        peer = w.get_extra_info("peername")
        c = Conn(r, w)
        try:
            ns = os.urandom(16)
            w.write(ns)
            await asyncio.wait_for(w.drain(), 10)

            async def hs():
                n = (await r.readexactly(1))[0]
                pl = await r.readexactly(n)
                nc = await r.readexactly(16)
                m = await r.readexactly(32)
                return pl, nc, m
            pl, nc, m = await asyncio.wait_for(hs(), 10)
            if pl != self.pid or not hmac.compare_digest(m, mac(self.psk, b"C", ns, nc, pl)):
                log.warning("rejected tunnel connection from %s (bad PSK/profile)", peer)
                c.release()
                return
            w.write(mac(self.psk, b"S", ns, nc, pl))
            await asyncio.wait_for(w.drain(), 10)
        except NETERR:
            c.release()
            return
        if len(self.idle) >= MAX_IDLE:
            c.release()
            return
        async with self.cond:
            self.idle.append(c)
            self.cond.notify()
        log.debug("pool connection from %s (idle=%d)", peer, len(self.idle))
        await c.fut

    async def take_idle(self, timeout):
        loop = asyncio.get_running_loop()
        deadline = loop.time() + timeout
        async with self.cond:
            while True:
                while self.idle:
                    c = self.idle.popleft()
                    if c.w.is_closing() or c.r.at_eof():
                        c.release()
                        continue
                    return c
                rem = deadline - loop.time()
                if rem <= 0:
                    return None
                try:
                    await asyncio.wait_for(self.cond.wait(), rem)
                except asyncio.TimeoutError:
                    return None

    async def open_session(self, kind, port):
        for _ in range(4):
            c = await self.take_idle(8)
            if c is None:
                log.warning("no tunnel connection available (is the client running?)")
                return None
            try:
                c.w.write(bytes([kind]) + struct.pack(">H", port))
                await asyncio.wait_for(c.w.drain(), 10)
                st = await asyncio.wait_for(c.r.readexactly(1), 10)
                if st == b"\x01":
                    return c
                c.release()
                log.warning("client could not reach 127.0.0.1:%d", port)
                return None
            except NETERR:
                c.release()
        return None

    def tcp_handler(self, port):
        async def h(ur, uw):
            tune(uw)
            c = await self.open_session(CMD_TCP, port)
            if c is None:
                close(uw)
                return
            try:
                await relay(ur, uw, c.r, c.w)
            finally:
                c.release()
        return h

    async def ping_loop(self):
        while True:
            await asyncio.sleep(IDLE_PING)
            alive = collections.deque()
            for c in self.idle:
                if c.w.is_closing() or c.r.at_eof():
                    c.release()
                    continue
                try:
                    c.w.write(bytes([CMD_PING]))
                    alive.append(c)
                except Exception:
                    c.release()
            self.idle = alive

    async def run(self):
        loop = asyncio.get_running_loop()
        ctx = None
        t = self.cfg.get("tls") or {}
        if t.get("enabled"):
            ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            ctx.minimum_version = ssl.TLSVersion.TLSv1_2
            ctx.load_cert_chain(t["cert"], t["key"])
        host, port = split_addr(self.cfg["listen"])
        await asyncio.start_server(self.on_tunnel, host, port, ssl=ctx, backlog=1024)
        log.info("tunnel listening on %s (%s)", self.cfg["listen"], "tls" if ctx else "tcp")
        asyncio.ensure_future(self.ping_loop())
        for m in self.cfg.get("maps", []):
            bh, bp = split_addr(m["bind"])
            target = int(m["target"])
            kinds = ("tcp", "udp") if m["type"] == "both" else (m["type"],)
            for k in kinds:
                if k == "tcp":
                    await asyncio.start_server(self.tcp_handler(target), bh, bp, backlog=1024)
                else:
                    p = UdpFront(self, target)
                    await loop.create_datagram_endpoint(lambda p=p: p, local_addr=(bh, bp))
                    asyncio.ensure_future(p.reaper())
                log.info("map %s %s:%d  ->  client 127.0.0.1:%d", k, bh, bp, target)
        await asyncio.Event().wait()


# ----------------------------------------------------------------------------- client
class Client:
    def __init__(self, cfg):
        self.cfg = cfg
        self.psk = cfg["psk"].encode()
        self.pid = str(cfg.get("profile_id", "default")).encode()
        self.host, self.port = split_addr(cfg["server"])
        t = cfg.get("tls") or {}
        self.ctx, self.fp = None, (t.get("fingerprint") or "").replace(":", "").lower()
        if t.get("enabled"):
            self.ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
            self.ctx.minimum_version = ssl.TLSVersion.TLSv1_2
            self.ctx.check_hostname = False
            self.ctx.verify_mode = ssl.CERT_NONE
        self.up = 0

    async def session(self):
        r, w = await asyncio.wait_for(
            asyncio.open_connection(self.host, self.port, ssl=self.ctx), 10)
        tune(w)
        counted = False
        try:
            if self.ctx and self.fp:
                der = w.get_extra_info("ssl_object").getpeercert(binary_form=True)
                if hashlib.sha256(der).hexdigest() != self.fp:
                    raise PermissionError("server certificate fingerprint mismatch")
            ns = await asyncio.wait_for(r.readexactly(16), 10)
            nc = os.urandom(16)
            w.write(bytes([len(self.pid)]) + self.pid + nc + mac(self.psk, b"C", ns, nc, self.pid))
            await asyncio.wait_for(w.drain(), 10)
            sm = await asyncio.wait_for(r.readexactly(32), 10)
            if not hmac.compare_digest(sm, mac(self.psk, b"S", ns, nc, self.pid)):
                raise PermissionError("server failed authentication (wrong PSK/profile?)")
            self.up += 1
            counted = True
            if self.up == 1:
                log.info("Connected ! (server %s:%d)", self.host, self.port)
            while True:
                cmd = (await asyncio.wait_for(r.readexactly(1), CLIENT_DEAD))[0]
                if cmd == CMD_PING:
                    continue
                port = struct.unpack(">H", await asyncio.wait_for(r.readexactly(2), 10))[0]
                if cmd == CMD_TCP:
                    await self.do_tcp(r, w, port)
                elif cmd == CMD_UDP:
                    await self.do_udp(r, w, port)
                return
        finally:
            if counted:
                self.up -= 1
                if self.up == 0:
                    log.warning("Disconnected from server")
            close(w)

    async def do_tcp(self, r, w, port):
        try:
            tr, tw = await asyncio.wait_for(asyncio.open_connection("127.0.0.1", port), 8)
        except NETERR:
            w.write(b"\x00")
            return
        tune(tw)
        w.write(b"\x01")
        await w.drain()
        await relay(tr, tw, r, w)

    async def do_udp(self, r, w, port):
        loop = asyncio.get_running_loop()

        class P(asyncio.DatagramProtocol):
            def datagram_received(s, data, addr):
                w.write(struct.pack(">H", len(data)) + data)
        try:
            t, _ = await loop.create_datagram_endpoint(P, remote_addr=("127.0.0.1", port))
        except OSError:
            w.write(b"\x00")
            return
        w.write(b"\x01")
        try:
            await w.drain()
            while True:
                n = struct.unpack(">H", await asyncio.wait_for(r.readexactly(2), 120))[0]
                t.sendto(await r.readexactly(n))
        except NETERR:
            pass
        finally:
            t.close()

    async def worker(self, i):
        await asyncio.sleep(0.15 * i)
        delay = 1.0
        while True:
            try:
                await self.session()
                delay = 0.2
            except PermissionError as e:
                log.error("%s", e)
                delay = 10
            except NETERR as e:
                log.debug("session error: %r", e)
                delay = min(delay * 2, 15)
            except Exception as e:
                log.error("unexpected: %r", e)
                delay = 5
            await asyncio.sleep(delay)

    async def run(self):
        n = max(1, min(int(self.cfg.get("pool", 8)), 64))
        log.info("client -> %s:%d (%s), pool=%d", self.host, self.port,
                 "tls" if self.ctx else "tcp", n)
        await asyncio.gather(*(self.worker(i) for i in range(n)))


def main():
    ap = argparse.ArgumentParser(description="NetBridge core " + VERSION)
    ap.add_argument("-c", "--config", required=False)
    ap.add_argument("--version", action="store_true")
    a = ap.parse_args()
    if a.version:
        print(VERSION)
        return 0
    if not a.config:
        ap.error("-c/--config is required")
    with open(a.config, encoding="utf-8") as f:
        cfg = json.load(f)
    logging.basicConfig(level=getattr(logging, cfg.get("log_level", "info").upper(), logging.INFO),
                        format="%(asctime)s %(levelname)s %(message)s", datefmt="%H:%M:%S")
    if not cfg.get("psk") or cfg.get("mode") not in ("server", "client"):
        print("invalid config: need mode and psk", file=sys.stderr)
        return 78
    obj = Server(cfg) if cfg["mode"] == "server" else Client(cfg)
    try:
        asyncio.run(obj.run())
    except KeyboardInterrupt:
        pass
    except OSError as e:
        log.error("fatal: %s", e)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
PYEOF
    python3 -c 'import ast,sys; ast.parse(open(sys.argv[1]).read())' "${CORE}.new" \
        || { rm -f "${CORE}.new"; error "Embedded core failed validation."; }
    chmod 0755 "${CORE}.new"
    mv -f "${CORE}.new" "$CORE"
}

install_core_if_missing() {
    if [ ! -f "$CORE" ] || ! cmp -s <(python3 "$CORE" --version 2>/dev/null) <(echo "$CORE_VERSION"); then
        install_core
    fi
}

# ------------------------------------------------------------------ prompts
ask() {
    local var="$1" prompt="$2" default="$3" input
    while true; do
        if [ -n "$default" ]; then printf '%b  ?%b %s [%s]: ' "$CYAN" "$NC" "$prompt" "$default"
        else printf '%b  ?%b %s: ' "$CYAN" "$NC" "$prompt"; fi
        if ! read -r input; then printf '\n' >&2; exit 130; fi
        [ -z "$input" ] && [ -n "$default" ] && input="$default"
        case "$prompt" in
            *'(y/n)'*)
                case "${input,,}" in y|yes) input=y ;; n|no) input=n ;; *) warn "Enter y or n."; continue ;; esac ;;
            *'(yes/no)'*)
                case "${input,,}" in yes) input=yes ;; no) input=no ;; *) warn "Enter yes or no."; continue ;; esac ;;
        esac
        break
    done
    printf -v "$var" '%s' "$input"
}

ask_required() {
    local var="$1" prompt="$2"
    while true; do
        ask "$var" "$prompt" ""
        [ -n "${!var}" ] && break
        warn "This field cannot be empty."
    done
}

ask_num_range() {
    local __var="$1" prompt="$2" def="$3" lo="$4" hi="$5" val
    while true; do
        ask val "$prompt" "$def"
        case "$val" in ''|*[!0-9]*) warn "Enter a whole number."; continue ;; esac
        [ "${#val}" -gt 9 ] && { warn "Number is too large."; continue; }
        val=$((10#$val))
        if [ "$val" -lt "$lo" ] || [ "$val" -gt "$hi" ]; then warn "Out of range: ${lo}..${hi}."; continue; fi
        printf -v "$__var" '%s' "$val"; return
    done
}

validate_label() { [[ "$1" =~ ^[A-Za-z0-9_-]{1,40}$ ]]; }

validate_ip() {
    local value="$1" part
    [[ "$value" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] || return 1
    local -a o; IFS=. read -r -a o <<< "$value"
    for part in "${o[@]}"; do (( 10#$part <= 255 )) || return 1; done
}

validate_host() {  # IPv4 or DNS name
    validate_ip "$1" && return 0
    [[ "$1" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$ ]]
}

port_in_use() {  # $1 port  $2 tcp|udp
    local flag="-ltn"; [ "$2" = udp ] && flag="-lun"
    ss $flag 2>/dev/null | awk '{print $4}' | grep -qE "[:.]${1}\$"
}

ask_psk() {
    local mode="$1" gen
    if [ "$mode" = "server" ]; then
        ask gen "Generate a random PSK? (y/n)" "y"
        if [ "$gen" = "y" ]; then
            PSK=$(openssl rand -hex 24 2>/dev/null || python3 -c 'import secrets;print(secrets.token_hex(24))')
            ok "PSK generated (shown in the summary; copy it to the other server)."
            return
        fi
    fi
    while true; do
        ask_required PSK "PSK (shared secret; must be identical on both servers)"
        if [ "${#PSK}" -lt 8 ]; then warn "Use at least 8 characters."; continue; fi
        break
    done
}

ask_profile_id() {
    info "Profile ID must be identical on both servers of a tunnel (any letters/digits)."
    while true; do
        ask PROFILE_ID "Profile ID" "default"
        [[ "$PROFILE_ID" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$ ]] && break
        warn "Use 1-64 letters, digits, dots, underscores or hyphens."
    done
}

ask_transport() {
    echo ""
    echo -e "  ${BOLD}Transport${NC}"
    echo "    1) tcp   plain TCP, fastest (traffic inside is only as private as what you tunnel)"
    echo "    2) tls   TCP wrapped in TLS (encrypted; recommended)"
    echo ""
    while true; do
        ask T_CHOICE "Transport" "2"
        case "$T_CHOICE" in 1|tcp) TRANSPORT=tcp; break ;; 2|tls) TRANSPORT=tls; break ;; *) warn "Enter 1 or 2." ;; esac
    done
}

service_exists() {
    [ -f "/etc/systemd/system/${APP}-$1.service" ] || [ -f "${CONFIG_DIR}/$1.json" ]
}

ask_service_name() {
    local ow
    while true; do
        ask LABEL "Service name (e.g. iran-foreign)" ""
        [ -z "$LABEL" ] && { warn "Service name cannot be empty."; continue; }
        validate_label "$LABEL" || { warn "Only letters, numbers, - and _ are allowed."; continue; }
        if service_exists "$LABEL"; then
            warn "Already exists: ${LABEL}"
            ask ow "Overwrite? (y/n)" "n"
            [ "$ow" = "y" ] && break
            continue
        fi
        break
    done
    SERVICE_NAME="${APP}-${LABEL}"
    SERVICE_FILE="/etc/systemd/system/${SERVICE_NAME}.service"
    CONFIG="${CONFIG_DIR}/${LABEL}.json"
}

# Port maps: <public port>[=<target port on the client machine>], tcp/udp/both
parse_port_entry() {
    local e="$1" bind target
    e="${e// /}"
    if [[ "$e" == *=* ]]; then bind="${e%%=*}"; target="${e#*=}"; else bind="$e"; target="$e"; fi
    [[ "$bind" =~ ^[0-9]{1,5}$ && "$target" =~ ^[0-9]{1,5}$ ]] || return 1
    bind=$((10#$bind)); target=$((10#$target))
    (( bind >= 1 && bind <= 65535 && target >= 1 && target <= 65535 )) || return 1
    printf '%s|%s' "$bind" "$target"
}

ask_ports() {
    local p ptype parsed bind target entry prev dup
    PORTS=()
    echo ""
    echo -e "  ${BOLD}Port mappings${NC}"
    info "Users connect to a PUBLIC port on THIS server; traffic comes out on the other"
    info "server at 127.0.0.1:<target>. Format: 443  or  2083=443  (public=target)."
    info "Comma-separated lists are fine (e.g. 80,443,2083=8443). Blank line to finish."
    while true; do
        ask p "Port(s)" ""
        [ -z "$p" ] && break
        while true; do
            ask ptype "Type for '$p' - tcp, udp or both" "tcp"
            ptype="${ptype,,}"
            case "$ptype" in tcp|udp|both) break ;; *) warn "Type tcp, udp or both." ;; esac
        done
        local IFS=','; local -a parts=($p); unset IFS
        for e in "${parts[@]}"; do
            [ -z "${e// /}" ] && continue
            if ! parsed=$(parse_port_entry "$e"); then warn "Invalid mapping: ${e}"; continue; fi
            bind="${parsed%%|*}"; target="${parsed##*|}"
            if [ "$bind" = "$PORT" ] && [ "$ptype" != udp ]; then warn "Port ${bind} is the tunnel port itself."; continue; fi
            dup=0
            for prev in "${PORTS[@]}"; do
                IFS='|' read -r pt pb pg <<< "$prev"
                if [ "$pb" = "$bind" ] && { [ "$pt" = both ] || [ "$ptype" = both ] || [ "$pt" = "$ptype" ]; }; then dup=1; break; fi
            done
            [ "$dup" = 1 ] && { warn "Public port ${bind}/${ptype} is already mapped."; continue; }
            for k in tcp udp; do
                [ "$ptype" = both ] || [ "$ptype" = "$k" ] || continue
                port_in_use "$bind" "$k" && warn "Port ${bind}/${k} is already in use on this machine; the service may fail to start."
            done
            PORTS+=("${ptype}|${bind}|${target}")
        done
    done
    [ ${#PORTS[@]} -eq 0 ] && warn "No port mappings: the tunnel will connect but forward nothing."
    return 0
}

# ------------------------------------------------------------------ TLS
make_cert() {
    mkdir -p "$TLS_DIR"; chmod 700 "$TLS_DIR"
    CERT_FILE="${TLS_DIR}/${LABEL}.crt"; KEY_FILE="${TLS_DIR}/${LABEL}.key"
    info "Creating a self-signed certificate (valid 10 years)..."
    openssl req -x509 -newkey rsa:2048 -sha256 -days 3650 -nodes \
        -keyout "$KEY_FILE" -out "$CERT_FILE" -subj "/CN=${LABEL}.netbridge" >/dev/null 2>&1 \
        || error "openssl could not create the certificate."
    chmod 600 "$KEY_FILE"; chmod 644 "$CERT_FILE"
    TLS_FP=$(cert_fingerprint "$CERT_FILE")
    ok "Certificate: ${CERT_FILE}"
}

cert_fingerprint() {
    openssl x509 -in "$1" -noout -fingerprint -sha256 2>/dev/null | cut -d= -f2 | tr -d ':' | tr 'A-F' 'a-f'
}

# ------------------------------------------------------------------ config + service
write_config() {
    local mode="$1" old_umask
    mkdir -p "$CONFIG_DIR"; chmod 700 "$CONFIG_DIR"
    old_umask=$(umask); umask 077
    NB_MODE="$mode" NB_PSK="$PSK" NB_PID="$PROFILE_ID" NB_TLS="$([ "$TRANSPORT" = tls ] && echo 1 || echo 0)" \
    NB_PORT="$PORT" NB_SERVER="${SERVER_IP}:${SERVER_PORT}" NB_POOL="$POOL" \
    NB_CERT="$CERT_FILE" NB_KEY="$KEY_FILE" NB_FP="$TLS_FP" NB_MAPS="$(printf '%s\n' "${PORTS[@]}")" \
    python3 - "$CONFIG" << 'PY'
import json, os, sys
e = os.environ
tls = e["NB_TLS"] == "1"
cfg = {"mode": e["NB_MODE"], "psk": e["NB_PSK"], "profile_id": e["NB_PID"], "log_level": "info"}
if e["NB_MODE"] == "server":
    cfg["listen"] = "0.0.0.0:" + e["NB_PORT"]
    cfg["tls"] = {"enabled": tls, "cert": e["NB_CERT"], "key": e["NB_KEY"]} if tls else {"enabled": False}
    maps = []
    for line in e["NB_MAPS"].splitlines():
        if line.strip():
            t, b, g = line.split("|")
            maps.append({"type": t, "bind": "0.0.0.0:" + b, "target": int(g)})
    cfg["maps"] = maps
else:
    cfg["server"] = e["NB_SERVER"]
    cfg["pool"] = int(e["NB_POOL"])
    cfg["tls"] = {"enabled": tls, "fingerprint": e["NB_FP"]} if tls else {"enabled": False}
with open(sys.argv[1], "w", encoding="utf-8") as f:
    json.dump(cfg, f, indent=2)
    f.write("\n")
PY
    local rc=$?
    umask "$old_umask"
    [ $rc -eq 0 ] || error "Could not write the configuration."
    chmod 600 "$CONFIG"
    ok "Config written: ${CONFIG}"
}

install_service() {
    local py; py=$(command -v python3)
    cat > "$SERVICE_FILE" << EOF
[Unit]
Description=NetBridge Tunnel (${LABEL})
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
ExecStart=${py} ${CORE} -c ${CONFIG}
Restart=always
RestartSec=5
RestartPreventExitStatus=78
TimeoutStopSec=15
LimitNOFILE=1048576
NoNewPrivileges=true
StandardOutput=journal
StandardError=journal
SyslogIdentifier=${SERVICE_NAME}

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    systemctl enable "$SERVICE_NAME" >/dev/null 2>&1
    ok "Service installed: ${SERVICE_NAME}"
}

SERVICE_STARTED="false"
start_service() {
    local waited=0
    SERVICE_STARTED="false"
    systemctl restart "$SERVICE_NAME"
    while [ "$waited" -lt 4 ]; do sleep 1; waited=$((waited+1)); systemctl is-active --quiet "$SERVICE_NAME" || break; done
    if systemctl is-active --quiet "$SERVICE_NAME"; then SERVICE_STARTED="true"; ok "Service is running."
    else warn "Service failed to start. Logs:"; journalctl -u "$SERVICE_NAME" -n 20 --no-pager; fi
}

detect_public_ip() {
    ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<NF;i++) if($i=="src"){print $(i+1);exit}}'
}

# ------------------------------------------------------------------ install flows
install_server() {
    hr "Install Server  (this machine has the PUBLIC ports users connect to - e.g. the Iran server)"
    install_core_if_missing
    ask_service_name
    ask_profile_id
    ask_transport
    echo ""
    ask_num_range PORT "Tunnel port (the other server connects here)" 8443 1 65535
    port_in_use "$PORT" tcp && warn "TCP ${PORT} is already in use here."
    echo ""
    ask_psk server
    [ "$TRANSPORT" = tls ] && { echo ""; make_cert; }
    ask_ports
    echo ""
    write_config server
    install_service
    start_service

    local pub; pub=$(detect_public_ip)
    echo ""
    if [ "$SERVICE_STARTED" = true ]; then echo -e "${GREEN}${BOLD}  Server installed successfully.${NC}"
    else echo -e "${YELLOW}${BOLD}  Server installed, but the service is not running. See logs above.${NC}"; fi
    echo ""
    echo -e "  Service    : ${BOLD}${SERVICE_NAME}${NC}"
    echo -e "  Transport  : ${BOLD}${TRANSPORT}${NC}"
    echo -e "  Tunnel port: ${BOLD}${PORT}${NC}   (this server's IP: ${BOLD}${pub:-?}${NC})"
    echo -e "  Profile ID : ${BOLD}${PROFILE_ID}${NC}"
    echo -e "  PSK        : ${BOLD}${PSK}${NC}"
    [ "$TRANSPORT" = tls ] && echo -e "  TLS fingerprint (SHA-256): ${BOLD}${TLS_FP}${NC}"
    local m; for m in "${PORTS[@]}"; do IFS='|' read -r t b g <<< "$m"; echo -e "  Map        : ${t} public ${BOLD}${b}${NC}  ->  other server 127.0.0.1:${BOLD}${g}${NC}"; done
    echo ""
    echo -e "  ${YELLOW}Firewall: allow TCP ${PORT} (tunnel)$(printf ' and each mapped port with its protocol').${NC}"
    echo -e "  ${DIM}Now run 'Install Client' on the OTHER server with the same transport, profile ID and PSK.${NC}"
    echo -e "  Logs       : journalctl -u ${SERVICE_NAME} -f"
    echo ""
}

install_client() {
    hr "Install Client  (this machine dials the server and hosts the real services - e.g. the foreign server)"
    install_core_if_missing
    ask_service_name
    ask_profile_id
    ask_transport
    echo ""
    while true; do
        ask_required SERVER_IP "Server IP or domain (the machine you ran 'Install Server' on)"
        validate_host "$SERVER_IP" && break
        warn "Enter a valid IPv4 address or domain name."
    done
    ask_num_range SERVER_PORT "Server tunnel port" 8443 1 65535
    echo ""
    ask_psk client
    TLS_FP=""
    if [ "$TRANSPORT" = tls ]; then
        echo ""
        info "Paste the server's TLS fingerprint to pin its certificate (protects against"
        info "man-in-the-middle). Leave blank to skip pinning (not recommended)."
        while true; do
            ask TLS_FP "TLS fingerprint (SHA-256 hex)" ""
            TLS_FP="$(echo "${TLS_FP,,}" | tr -d ': ')"
            [ -z "$TLS_FP" ] && { warn "Certificate pinning disabled."; break; }
            [[ "$TLS_FP" =~ ^[0-9a-f]{64}$ ]] && break
            warn "A SHA-256 fingerprint is 64 hex characters."
        done
    fi
    echo ""
    info "Pool = idle tunnel connections kept ready (more = better for many simultaneous users)."
    ask_num_range POOL "Connection pool size" 8 1 64
    echo ""
    PORTS=()
    write_config client
    install_service
    start_service

    echo ""
    if [ "$SERVICE_STARTED" = true ]; then echo -e "${GREEN}${BOLD}  Client installed successfully.${NC}"
    else echo -e "${YELLOW}${BOLD}  Client installed, but the service is not running. See logs above.${NC}"; fi
    echo ""
    echo -e "  Service   : ${BOLD}${SERVICE_NAME}${NC}"
    echo -e "  Server    : ${BOLD}${SERVER_IP}:${SERVER_PORT}${NC} (${TRANSPORT})"
    echo -e "  Pool      : ${BOLD}${POOL}${NC}"
    echo ""
    echo -e "  ${DIM}Look for 'Connected !' in the logs. Real services (x-ui, SSH, ...) must listen on"
    echo -e "  127.0.0.1:<target> on THIS machine.${NC}"
    echo -e "  Logs      : journalctl -u ${SERVICE_NAME} -f"
    echo ""
}

# ------------------------------------------------------------------ management
list_services() {
    local cfg name
    for cfg in "${CONFIG_DIR}"/*.json; do
        [ -f "$cfg" ] || continue
        name=$(basename "$cfg" .json)
        [ -f "/etc/systemd/system/${APP}-${name}.service" ] && echo "${APP}-${name}.service"
    done | sort -u
}

PICKED_SVC=""
pick_service() {
    PICKED_SVC=""
    local prompt="${1:-Select service}" i st
    mapfile -t SERVICES < <(list_services)
    if [ ${#SERVICES[@]} -eq 0 ]; then warn "No NetBridge services found."; return 1; fi
    if [ ${#SERVICES[@]} -eq 1 ]; then PICKED_SVC="${SERVICES[0]}"; return 0; fi
    echo -e "  ${BOLD}Available services:${NC}"
    for i in "${!SERVICES[@]}"; do
        if systemctl is-active --quiet "${SERVICES[$i]}"; then st="${GREEN}running${NC}"; else st="${RED}stopped${NC}"; fi
        echo -e "    $((i+1)))  ${SERVICES[$i]}   [${st}]"
    done
    echo ""
    ask_num_range IDX "$prompt" 1 1 "${#SERVICES[@]}"
    PICKED_SVC="${SERVICES[$((IDX-1))]}"
}

cfg_of() { echo "${CONFIG_DIR}/${1#${APP}-}"; }

show_status() {
    hr "Service Status"
    mapfile -t SERVICES < <(list_services)
    [ ${#SERVICES[@]} -eq 0 ] && { warn "No NetBridge services found."; return; }
    local svc
    for svc in "${SERVICES[@]}"; do
        echo -e "${BOLD}${svc}${NC}"
        systemctl status "$svc" --no-pager --lines=5 2>/dev/null || true
        echo ""
    done
}

service_control() {
    hr "Service Control"
    pick_service "Manage" || return 0
    local svc="${PICKED_SVC%.service}"
    echo ""
    echo "  1)  Restart"; echo "  2)  Stop"; echo "  3)  Start"; echo "  4)  Status"; echo "  0)  Back"; echo ""
    ask ACT "Action" "1"
    case "$ACT" in
        1) systemctl restart "$svc"; sleep 2; systemctl is-active --quiet "$svc" && ok "Running." || warn "Failed to start - see logs." ;;
        2) systemctl stop "$svc" && ok "Stopped." || warn "Could not stop." ;;
        3) systemctl start "$svc"; sleep 2; systemctl is-active --quiet "$svc" && ok "Running." || warn "Failed to start - see logs." ;;
        4) systemctl status "$svc" --no-pager --lines=10 2>/dev/null || true ;;
        0|"") return 0 ;;
        *) warn "Invalid action." ;;
    esac
}

edit_config() {
    hr "Edit Config"
    pick_service "Edit config for" || return 0
    local svc="${PICKED_SVC%.service}" cfg ed="${EDITOR:-}" cand
    cfg="$(cfg_of "$svc").json"
    [ -f "$cfg" ] || { warn "No config file for ${svc}."; return 0; }
    if [ -z "$ed" ]; then for cand in nano vim vi; do command -v "$cand" >/dev/null 2>&1 && { ed="$cand"; break; }; done; fi
    [ -z "$ed" ] && { warn "No editor found (nano/vim/vi)."; return 0; }
    cp "$cfg" "${cfg}.bak" && info "Backup saved: ${cfg}.bak"
    "$ed" "$cfg"
    if ! python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$cfg" 2>/dev/null; then
        warn "The file is not valid JSON."
        ask REVERT "Restore the backup? (y/n)" "y"
        [ "$REVERT" = "y" ] && cp "${cfg}.bak" "$cfg" && ok "Reverted."
        return 0
    fi
    ask DORESTART "Restart the service to apply changes? (y/n)" "y"
    [ "$DORESTART" = "y" ] && { systemctl restart "$svc"; sleep 2; systemctl is-active --quiet "$svc" && ok "Running with new config." || warn "Failed to start - check the config."; }
}

show_logs() { hr "Logs"; pick_service "Logs for" || return 0; journalctl -u "$PICKED_SVC" -n 80 --no-pager; }

show_logs_live() {
    hr "Live Logs"
    pick_service "Follow logs for" || return 0
    info "Following ${PICKED_SVC} - press Ctrl+C to return to the menu."
    trap ' ' INT
    journalctl -u "$PICKED_SVC" -n 40 -f --no-pager
    trap - INT
    echo ""; ok "Stopped following logs."
}

show_info() {
    hr "Connection Info"
    pick_service "Show info for" || return 0
    local svc="${PICKED_SVC%.service}" cfg
    cfg="$(cfg_of "$svc").json"
    python3 - "$cfg" << 'PY'
import hashlib, json, ssl, sys
c = json.load(open(sys.argv[1]))
print("  Mode       :", c["mode"])
print("  Profile ID :", c.get("profile_id"))
print("  PSK        :", c["psk"])
t = c.get("tls") or {}
print("  Transport  :", "tls" if t.get("enabled") else "tcp")
if c["mode"] == "server":
    print("  Tunnel     :", c["listen"])
    if t.get("enabled"):
        der = ssl.PEM_cert_to_DER_cert(open(t["cert"]).read())
        print("  Fingerprint:", hashlib.sha256(der).hexdigest())
    for m in c.get("maps", []):
        print("  Map        : %s %s -> client 127.0.0.1:%s" % (m["type"], m["bind"], m["target"]))
else:
    print("  Server     :", c["server"])
    print("  Pool       :", c.get("pool"))
    print("  Pinned FP  :", t.get("fingerprint") or "(none)")
PY
}

update_core() {
    hr "Update Core"
    install_core
    ok "Core written: ${CORE} (v${CORE_VERSION})"
    mapfile -t SERVICES < <(list_services)
    [ ${#SERVICES[@]} -eq 0 ] && return 0
    ask RS "Restart all services now to use it? (y/n)" "y"
    if [ "$RS" = "y" ]; then
        local s; for s in "${SERVICES[@]}"; do systemctl restart "${s%.service}"; ok "Restarted ${s%.service}"; done
    fi
}

tester() {
    hr "Tester - can this machine reach the other server's tunnel port?"
    local host port
    while true; do ask_required host "Other server IP or domain"; validate_host "$host" && break; warn "Invalid host."; done
    ask_num_range port "Tunnel port" 8443 1 65535
    if timeout 6 bash -c "exec 3<>/dev/tcp/${host}/${port}" 2>/dev/null; then
        ok "TCP ${host}:${port} is reachable."
    else
        warn "Cannot connect to ${host}:${port}. Check that the server is running, the port matches,"
        warn "and the firewall / cloud security group allows TCP ${port}."
    fi
}

uninstall() {
    hr "Remove"
    mapfile -t SERVICES < <(list_services)
    [ ${#SERVICES[@]} -eq 0 ] && { warn "No NetBridge services found."; return; }
    local i
    echo "Installed services:"
    for i in "${!SERVICES[@]}"; do echo "  $((i+1)))  ${SERVICES[$i]}"; done
    echo "  a)  Remove ALL"; echo ""
    ask IDX "Select number (or a)" ""
    if [ "$IDX" = "a" ]; then TARGETS=("${SERVICES[@]}")
    else
        if ! [[ "$IDX" =~ ^[0-9]{1,9}$ ]] || (( 10#$IDX < 1 || 10#$IDX > ${#SERVICES[@]} )); then warn "Invalid selection."; return 1; fi
        TARGETS=("${SERVICES[$((10#$IDX-1))]}")
    fi
    warn "Will stop and remove: ${TARGETS[*]}"
    ask CONFIRM "Confirm? (yes/no)" "no"
    [ "$CONFIRM" != "yes" ] && { info "Cancelled."; return; }
    local svc n
    for svc in "${TARGETS[@]}"; do
        n="${svc%.service}"
        systemctl stop "$n" 2>/dev/null || true
        systemctl disable "$n" 2>/dev/null || true
        rm -f "/etc/systemd/system/${n}.service" "${CONFIG_DIR}/${n#${APP}-}.json" "${CONFIG_DIR}/${n#${APP}-}.json.bak"
        rm -f "${TLS_DIR}/${n#${APP}-}.crt" "${TLS_DIR}/${n#${APP}-}.key"
        ok "Removed: ${n}"
    done
    systemctl daemon-reload
    rmdir "$TLS_DIR" "$CONFIG_DIR" 2>/dev/null || true
    mapfile -t SERVICES < <(list_services)
    [ ${#SERVICES[@]} -eq 0 ] && rm -rf "$CORE_DIR"
    ok "Done."
}

show_banner() { echo ""; echo -e "  ${CYAN}${BOLD}NetBridge Tunnel Manager${NC}  v${CORE_VERSION}"; echo ""; }

show_menu() {
    echo -e "${BOLD}  Select an option:${NC}"
    echo ""
    echo -e "  ${BOLD}Install${NC}"
    echo "    1)  Install Server  (public ports - e.g. Iran)"
    echo "    2)  Install Client  (real services - e.g. foreign)"
    echo ""
    echo -e "  ${BOLD}Manage${NC}"
    echo "    3)  Service Status"
    echo "    4)  Service Control"
    echo "    5)  Edit Config"
    echo "    6)  Connection Info (PSK / fingerprint / maps)"
    echo ""
    echo -e "  ${BOLD}Logs${NC}"
    echo "    7)  Recent Logs"
    echo "    8)  Live Logs"
    echo ""
    echo -e "  ${BOLD}Other${NC}"
    echo "    9)  Tester (is the other server's port reachable?)"
    echo "   10)  Update Core"
    echo "   11)  Remove"
    echo "    0)  Exit"
    echo ""
    ask CHOICE "Choice" ""
}

run_action() { ( "$@" ); return 0; }
pause() { echo ""; printf '  Press Enter to return: '; read -r _ || exit 130; }

if [ "${BASH_SOURCE[0]}" != "${0}" ]; then return 0 2>/dev/null || true; fi

[ "$EUID" -ne 0 ] && { echo -e "${RED}[ERR ]${NC}  Run as root: sudo bash $0"; exit 1; }
ensure_runtime_dependencies

while true; do
    clear 2>/dev/null || true
    show_banner
    show_menu
    case "$CHOICE" in
        1) run_action install_server ;;
        2) run_action install_client ;;
        3) run_action show_status ;;
        4) run_action service_control ;;
        5) run_action edit_config ;;
        6) run_action show_info ;;
        7) run_action show_logs ;;
        8) run_action show_logs_live ;;
        9) run_action tester ;;
        10) run_action update_core ;;
        11) run_action uninstall ;;
        0) echo -e "\n  ${CYAN}Bye.${NC}\n"; exit 0 ;;
        *) warn "Invalid choice: ${CHOICE}" ;;
    esac
    pause
done
