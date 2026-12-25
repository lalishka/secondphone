#!/usr/bin/env bash
# Adds up what this server received and sent this month and, at a limit, stops
# new file transfers through the relay until the next month. Calls that work
# the phones go on. secondphone-files-month.timer runs it every 5 minutes.
#
# It only makes and removes <FILES_OFF>.month. The owner's own switch is
# <FILES_OFF> itself, which this never touches: either one stops transfers.
#
# The kernel's counters start at 0 with every boot. The sums are kept in STATE
# as "<month> <received> <sent> <rx counter> <tx counter> <boot id>", so they
# never shrink in a month. What the counters hold at the first run may be of
# any month: that run only notes where they stand. Months are in UTC. AWS says only that the allowance resets every month, not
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

if [ -e "$STATE" ]; then
  month='' in='' out='' last_rx='' last_tx='' was=''
  read -r month in out last_rx last_tx was < "$STATE" || true
  # A broken sum must not read as "nothing used": say so and change nothing.
  [[ $month =~ ^[0-9]{4}-[0-9]{2}$ && "$in $out $last_rx $last_tx" =~ ^[0-9]+\ [0-9]+\ [0-9]+\ [0-9]+$ && -n $was ]] ||
    fail "$STATE is damaged; put '$MONTH <bytes received> <bytes sent> $rx $tx $boot' in it"
  # A clock that went back must not start a month anew, now or when it is right again.
  [[ ! $MONTH < $month ]] || fail "it is $MONTH here but $STATE is of $month already; check the clock"
  # Each counter by itself: one that is below its last value began at 0 again.
  if [ "$boot" != "$was" ] || [ "$rx" -lt "$last_rx" ]; then last_rx=0; fi
  if [ "$boot" != "$was" ] || [ "$tx" -lt "$last_tx" ]; then last_tx=0; fi
  [ "$month" = "$MONTH" ] || { in=0; out=0; }
else
  in=0 out=0 last_rx=$rx last_tx=$tx
  echo "files-month: first run, counting from now; add what this month has used before to $STATE"
fi
in=$((in + rx - last_rx))
out=$((out + tx - last_tx))
total=$((in + out))

mkdir -p "$(dirname "$STATE")"
printf '%s %s %s %s %s %s\n' "$MONTH" "$in" "$out" "$rx" "$tx" "$boot" > "$STATE.new"
mv -f "$STATE.new" "$STATE"

auto=$FILES_OFF.month
if [ "$total" -ge $((LIMIT_GB * 1000000000)) ]; then
  if [ ! -e "$auto" ]; then
    mkdir -p "$(dirname "$auto")"
    : > "$auto"
    echo "files-month: $((in / 1000000000)) GB in and $((out / 1000000000)) GB out this month, limit $LIMIT_GB GB: new file transfers stop until next month"
  fi
elif [ -e "$auto" ]; then
  rm -f "${auto:?}"
  echo "files-month: $((in / 1000000000)) GB in and $((out / 1000000000)) GB out this month, limit $LIMIT_GB GB: file transfers are on again"
fi
