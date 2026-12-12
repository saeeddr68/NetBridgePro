#!/usr/bin/env bash
# NetBridge Pro v.1.0.1 — signed Manager bootstrap (fresh install only)
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
fail(){ printf 'ERROR: %s\n' "$*" >&2; exit 1; }
[[ $(id -u) == 0 ]] || fail 'Run as root'
[[ $(uname -s) == Linux ]] || fail 'Linux required'
case $(uname -m) in x86_64) arch=amd64;; aarch64) arch=arm64;; *) fail 'Unsupported architecture';; esac
for cmd in curl openssl python3 flock install mktemp ln; do command -v "$cmd" >/dev/null || fail "Missing dependency: $cmd"; done
repo=${1:-saeeddr68/NetBridgePro}; [[ $repo =~ ^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$ ]] || fail 'Usage: bash install.sh OWNER/REPO'
base="https://github.com/$repo/releases/download/v.1.0.1"
# Refuse unsafe parent directories, including symlinks.
python3 - <<'PY'
import os,stat
for p in ('/','/usr','/usr/local','/usr/local/bin','/run'):
 s=os.lstat(p)
 if not stat.S_ISDIR(s.st_mode) or s.st_uid!=0 or s.st_mode&0o022: raise SystemExit('Unsafe directory: '+p)
PY
python3 - <<'PY'
import os, stat
directory = '/run/netbridge-bootstrap'
try:
    os.mkdir(directory, 0o700)
except FileExistsError:
    pass
s = os.lstat(directory)
if not stat.S_ISDIR(s.st_mode) or s.st_uid != 0 or stat.S_IMODE(s.st_mode) != 0o700:
    raise SystemExit('Unsafe bootstrap lock directory')
path = directory + '/bootstrap.lock'
fd = os.open(path, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
try:
    s = os.fstat(fd)
    if not stat.S_ISREG(s.st_mode) or s.st_uid != 0 or s.st_nlink != 1 or stat.S_IMODE(s.st_mode) != 0o600:
        raise SystemExit('Unsafe bootstrap lock file')
finally:
    os.close(fd)
PY
exec 9<>/run/netbridge-bootstrap/bootstrap.lock
flock -n 9 || fail 'Another bootstrap is running'
target=/usr/local/bin/netbridge
[[ ! -e $target && ! -L $target ]] || fail 'Manager already exists; use Update Manager'
work=$(mktemp -d /usr/local/bin/.netbridge-bootstrap.XXXXXXXX)
trap 'rm -rf -- "$work"' EXIT
fetch(){ curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 180 --max-filesize "$2" -o "$work/$1" "$base/$1"; }
fetch manifest.json 65536
fetch manifest.sig 64
python3 - "$work" <<'PY'
import sys,pathlib
p=pathlib.Path(sys.argv[1]); (p/'publisher.der').write_bytes(bytes.fromhex('302a300506032b657003210057966743ff76876bc953360517ea02adfb5d946b9d866f93af9363447dc05392'))
if (p/'manifest.sig').stat().st_size!=64: raise SystemExit('Invalid signature length')
PY
openssl pkeyutl -verify -pubin -keyform DER -inkey "$work/publisher.der" -rawin -in "$work/manifest.json" -sigfile "$work/manifest.sig" >/dev/null
name="netbridge-linux-$arch"
fetch "$name" 67108864
python3 - "$work" "$arch" <<'PY'
import sys,json,pathlib,hashlib,struct
p=pathlib.Path(sys.argv[1]); arch=sys.argv[2]
def unique(pairs):
 d={}; seen=set()
 for k,v in pairs:
  if k.lower() in seen: raise ValueError('Duplicate manifest key')
  seen.add(k.lower()); d[k]=v
 return d
m=json.loads((p/'manifest.json').read_bytes(),object_pairs_hook=unique)
if m['schema']!=1 or m['product']!='NetBridge Pro' or m['release']!='v.1.0.1': raise SystemExit('Invalid manifest')
a=[a for a in m['artifacts'] if a['component']=='manager' and a['os']=='linux' and a['arch']==arch]
name='netbridge-linux-'+arch
if len(a)!=1 or a[0]['filename']!=name or a[0]['version']!='1.0.1': raise SystemExit('Invalid Manager metadata')
b=(p/name).read_bytes()
if not 0<len(b)<=67108864 or len(b)!=a[0]['size'] or hashlib.sha256(b).hexdigest()!=a[0]['sha256']: raise SystemExit('Artifact verification failed')
if len(b)<64 or b[:6]!=b'\x7fELF\x02\x01' or struct.unpack_from('<H',b,18)[0]!=(62 if arch=='amd64' else 183): raise SystemExit('Invalid ELF architecture')
PY
install -m 0755 "$work/$name" "$work/manager"
actual_version=$("$work/manager" --version)
[[ "$actual_version" == "NetBridge Manager v.1.0.1" ]] || fail 'Unexpected Manager version'
printf '%s\n' "$actual_version"
ln -T "$work/manager" "$target"
printf 'Manager installed. Run: netbridge\nTunnel services were not changed.\n'

# Launch the Manager menu only on an interactive terminal.
if [[ -t 0 && -t 1 ]]; then
    rm -rf -- "$work"
    trap - EXIT
    flock -u 9
    exec 9>&-
    exec "$target" menu
fi
