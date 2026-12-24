#!/usr/bin/env bash
# Adds up what this server received and sent this month and, at a limit, stops
# new file transfers through the relay until the next month. Calls that work
# the phones go on. secondphone-files-month.timer runs it every 5 minutes.
#
# It only makes and removes <FILES_OFF>.month. The owner's own switch is
# <FILES_OFF> itself, which this never touches: either one stops transfers.
#
# The kernel's counters start at 0 with every boot. The sum is kept in STATE
# as "<month> <bytes> <counter> <boot id>", so it never shrinks in a month.
# Months are in UTC. AWS says only that the allowance resets every month, not
# at which hour, so keep the limit well below the allowance.
set -euo pipefail
LIMIT_GB=${LIMIT_GB:-800}
FILES_OFF=${FILES_OFF:-/etc/secondphone-relay/files-off}
STATE=${STATE:-/var/lib/secondphone-files-month/state}
# Read elsewhere in tests.
NET=${NET:-/sys/class/net}
BOOT_ID=${BOOT_ID:-/proc/sys/kernel/random/boot_id}
MONTH=${MONTH:-$(date -u +%Y-%m)}

fail() { echo "files-month: $*" >&2; exit 1; }
[[ $LIMIT_GB =~ ^[1-9][0-9]{0,6}$ ]] || fail "LIMIT_GB must be a whole number of GB, not '$LIMIT_GB'"
[[ $MONTH =~ ^[0-9]{4}-[0-9]{2}$ ]] || fail "MONTH must be YYYY-MM"

IFACE=${IFACE:-$(ip -o route get 1.1.1.1 2>/dev/null | sed -n 's/.* dev \([^ ]*\).*/\1/p')}
[ -n "$IFACE" ] || fail "no network interface found; set IFACE"
rx=$(cat "$NET/$IFACE/statistics/rx_bytes") || fail "cannot read the counters of $IFACE"
tx=$(cat "$NET/$IFACE/statistics/tx_bytes") || fail "cannot read the counters of $IFACE"
boot=$(cat "$BOOT_ID") || fail "cannot read the boot id"
[[ $rx =~ ^[0-9]+$ && $tx =~ ^[0-9]+$ && $boot =~ ^[0-9a-f-]+$ ]] || fail "the counters are not numbers"
now=$((rx + tx))

month=$MONTH total=0 last=0 was=
if [ -e "$STATE" ]; then
  read -r month total last was < "$STATE" || true
  # A broken sum must not read as "nothing used": say so and change nothing.
  [[ $month =~ ^[0-9]{4}-[0-9]{2}$ && $total =~ ^[0-9]+$ && $last =~ ^[0-9]+$ && -n $was ]] ||
    fail "$STATE is damaged; put '<YYYY-MM> <bytes this month> 0 -' in it"
fi
if [ "$boot" = "$was" ] && [ "$now" -ge "$last" ]; then new=$((now - last)); else new=$now; fi
[ "$month" = "$MONTH" ] || total=0
total=$((total + new))

mkdir -p "$(dirname "$STATE")"
printf '%s %s %s %s\n' "$MONTH" "$total" "$now" "$boot" > "$STATE.new"
mv -f "$STATE.new" "$STATE"

auto=$FILES_OFF.month
if [ "$total" -ge $((LIMIT_GB * 1000000000)) ]; then
  if [ ! -e "$auto" ]; then
    mkdir -p "$(dirname "$auto")"
    : > "$auto"
    echo "files-month: $((total / 1000000000)) GB this month, limit $LIMIT_GB GB: new file transfers stop until next month"
  fi
elif [ -e "$auto" ]; then
  rm -f "${auto:?}"
  echo "files-month: $((total / 1000000000)) GB this month, limit $LIMIT_GB GB: file transfers are on again"
fi
