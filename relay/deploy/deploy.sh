#!/usr/bin/env bash
# Deploy the relay in this checkout to one host, or roll back to the binary
# it replaced. Run from anywhere; ssh options go after the host.
#
#   relay/deploy/deploy.sh deploy   ubuntu@relay.sp.example.com -i ~/.ssh/key.pem
#   relay/deploy/deploy.sh rollback ubuntu@relay.sp.example.com -i ~/.ssh/key.pem
#
# deploy: builds linux binary here, keeps the running one as
# /usr/local/bin/secondphone-relay.prev-<UTC time>, installs the socket unit and
# drop-in, restarts once and prints the relay's log from that restart.
# The first deploy onto a host without the socket unit hands port 443 to
# systemd: calls fail for about a second that one time. Later deploys lose none.
set -euo pipefail
mode=${1:?usage: deploy.sh deploy|rollback user@host [ssh options]}
host=${2:?usage: deploy.sh deploy|rollback user@host [ssh options]}
shift 2
here=$(cd "$(dirname "$0")" && pwd)

remote() { ssh "$@" "$host" 'sudo bash -s'; }

# Prints the relay log since $since and waits up to 30s for a phone to come back.
report='
for _ in $(seq 60); do
  out=$(journalctl -u secondphone-relay --since "$since" --no-pager -o short-precise)
  if grep -q "phone online" <<<"$out"; then break; fi
  sleep 0.5
done
echo "service: $(systemctl is-active secondphone-relay.service) socket: $(systemctl is-active secondphone-relay.socket || true)"
grep -E "Stopping|Started|draining|stopped|relay: control|phone online" <<<"$out" | head -20 || true
'

case $mode in
deploy)
  case $(ssh "$@" "$host" uname -m) in
  x86_64) goarch=amd64 ;;
  aarch64) goarch=arm64 ;;
  *) echo "unknown architecture" >&2; exit 1 ;;
  esac
  work=$(mktemp -d)
  (cd "$here/.." && CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go build -trimpath -o "$work/secondphone-relay" ./cmd/secondphone-relay)
  if grep -aqE 'test-api[.]pki[.]goog|preprod[-]publicca' "$work/secondphone-relay"; then
    echo "the binary names a Google test server" >&2; exit 1
  fi
  # A fresh private directory on the host, not fixed names in /tmp another
  # account there could place first.
  stage=$(ssh "$@" "$host" 'mktemp -d')
  case $stage in /tmp/tmp.*) ;; *) echo "unexpected staging directory" >&2; exit 1 ;; esac
  scp -q "$@" "$work/secondphone-relay" "$here/secondphone-relay.socket" "$here/socket.conf" "$host:$stage/"
  remote "$@" <<REMOTE
set -euo pipefail
stage=$stage
ts=\$(date -u +%Y%m%dT%H%M%SZ)
cp -p /usr/local/bin/secondphone-relay /usr/local/bin/secondphone-relay.prev-\$ts
install -m 755 "\$stage/secondphone-relay" /usr/local/bin/secondphone-relay.new
mv -f /usr/local/bin/secondphone-relay.new /usr/local/bin/secondphone-relay
first=0
[ -f /etc/systemd/system/secondphone-relay.socket ] || first=1
install -m 644 "\$stage/secondphone-relay.socket" /etc/systemd/system/secondphone-relay.socket
install -d /etc/systemd/system/secondphone-relay.service.d
install -m 644 "\$stage/socket.conf" /etc/systemd/system/secondphone-relay.service.d/socket.conf
rm -rf "\${stage:?}"
systemctl daemon-reload
since=\$(date '+%Y-%m-%d %H:%M:%S')
if [ \$first = 1 ]; then
  echo "first deploy with the socket unit: handing port 443 to systemd"
  systemctl stop secondphone-relay.service
  systemctl enable --now secondphone-relay.socket
  systemctl start secondphone-relay.service
else
  systemctl restart secondphone-relay.service
fi
echo "backup: /usr/local/bin/secondphone-relay.prev-\$ts"
$report
REMOTE
  ;;
rollback)
  remote "$@" <<REMOTE
set -euo pipefail
prev=\$(ls -1 /usr/local/bin/secondphone-relay.prev-* | sort | tail -1)
echo "restoring \$prev"
cp -p "\$prev" /usr/local/bin/secondphone-relay.new
mv -f /usr/local/bin/secondphone-relay.new /usr/local/bin/secondphone-relay
mv "\$prev" "\$prev.restored"
since=\$(date '+%Y-%m-%d %H:%M:%S')
if grep -q LISTEN_FDS /usr/local/bin/secondphone-relay; then
  systemctl restart secondphone-relay.service
else
  echo "that binary binds port 443 itself: removing the socket unit"
  systemctl stop secondphone-relay.service
  systemctl disable --now secondphone-relay.socket || true
  rm -f /etc/systemd/system/secondphone-relay.socket /etc/systemd/system/secondphone-relay.service.d/socket.conf
  systemctl daemon-reload
  systemctl start secondphone-relay.service
fi
$report
REMOTE
  ;;
*) echo "usage: deploy.sh deploy|rollback user@host [ssh options]" >&2; exit 2 ;;
esac
