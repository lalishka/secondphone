#!/usr/bin/env bash
# Adds up what this server received and sent this month and, at a limit, stops
# new file transfers through the relay until the next month. Calls that work
# the phones go on. secondphone-files-month.timer runs it every 5 minutes.
#
# It only makes and removes <FILES_OFF>.month. The owner's own switch is
# <FILES_OFF> itself, which this never touches: either one stops transfers.
#
# The kernel's counters start at 0 with every boot. The sums are kept in STATE
# as "<month> <received> <sent> <rx counter> <tx counter> <boot id>". What the
# counters hold at the first run may be of any month: that run only notes where
# they stand.
#
# A clock can be wrong for a while. Another month than the one in STATE is
# believed only after NEW_MONTH_RUNS runs in a row, a day. Until then it is a
# second line, "<month> <runs> <received> <sent>", and a stop stays. When the
# clock is right again, that line is added to the sum, so nothing is lost.
#
# Months are in UTC. AWS says only that the allowance resets every month, not
# at which hour, so keep the limit well below the allowance.
set -euo pipefail
LIMIT_GB=${LIMIT_GB:-800}
NEW_MONTH_RUNS=${NEW_MONTH_RUNS:-288}
FILES_OFF=${FILES_OFF:-/etc/secondphone-relay/files-off}
STATE=${STATE:-/var/lib/secondphone-files-month/state}
# Read elsewhere in tests.
NET=${NET:-/sys/class/net}
BOOT_ID=${BOOT_ID:-/proc/sys/kernel/random/boot_id}
MONTH=${MONTH:-$(date -u +%Y-%m)}

fail() { echo "files-month: $*" >&2; exit 1; }
[[ $LIMIT_GB =~ ^[1-9][0-9]{0,6}$ ]] || fail "LIMIT_GB must be a whole number of GB, not '$LIMIT_GB'"
[[ $NEW_MONTH_RUNS =~ ^[1-9][0-9]{0,4}$ ]] || fail "NEW_MONTH_RUNS must be a whole number, not '$NEW_MONTH_RUNS'"
[[ $MONTH =~ ^[0-9]{4}-[0-9]{2}$ ]] || fail "MONTH must be YYYY-MM"

IFACE=${IFACE:-$(ip -o route get 1.1.1.1 2>/dev/null | sed -n 's/.* dev \([^ ]*\).*/\1/p')}
[ -n "$IFACE" ] || fail "no network interface found; set IFACE"
rx=$(cat "$NET/$IFACE/statistics/rx_bytes") || fail "cannot read the counters of $IFACE"
tx=$(cat "$NET/$IFACE/statistics/tx_bytes") || fail "cannot read the counters of $IFACE"
boot=$(cat "$BOOT_ID") || fail "cannot read the boot id"
[[ $rx =~ ^[0-9]+$ && $tx =~ ^[0-9]+$ && $boot =~ ^[0-9a-f-]+$ ]] || fail "the counters are not numbers"

next='' runs=0 next_in=0 next_out=0
if [ -e "$STATE" ]; then
  month='' in='' out='' last_rx='' last_tx='' was='' second=''
  { read -r month in out last_rx last_tx was || true; read -r second || true; } < "$STATE"
  # A broken sum must not read as "nothing used": say so and change nothing.
  [[ $month =~ ^[0-9]{4}-[0-9]{2}$ && "$in $out $last_rx $last_tx" =~ ^[0-9]+\ [0-9]+\ [0-9]+\ [0-9]+$ && -n $was &&
    ( -z $second || $second =~ ^[0-9]{4}-[0-9]{2}\ [0-9]+\ [0-9]+\ [0-9]+$ ) ]] ||
    fail "$STATE is damaged; put '$MONTH <bytes received> <bytes sent> $rx $tx $boot' in it"
  [ -z "$second" ] || read -r next runs next_in next_out <<< "$second"
  # Each counter by itself: one that is below its last value began at 0 again.
  if [ "$boot" != "$was" ] || [ "$rx" -lt "$last_rx" ]; then last_rx=0; fi
  if [ "$boot" != "$was" ] || [ "$tx" -lt "$last_tx" ]; then last_tx=0; fi
else
  month=$MONTH in=0 out=0 last_rx=$rx last_tx=$tx
  echo "files-month: first run, counting from now; add what this month has used before to $STATE"
fi
if [ -n "$next" ] && [ "$next" != "$MONTH" ]; then # that month did not last
  in=$((in + next_in)) out=$((out + next_out))
  next='' runs=0 next_in=0 next_out=0
fi
if [ "$month" = "$MONTH" ]; then
  in=$((in + rx - last_rx)) out=$((out + tx - last_tx))
else
  [ -n "$next" ] || echo "files-month: it is $MONTH here and $STATE is of $month; waiting to see that it lasts"
  next=$MONTH runs=$((runs + 1)) next_in=$((next_in + rx - last_rx)) next_out=$((next_out + tx - last_tx))
  if [ "$runs" -ge "$NEW_MONTH_RUNS" ]; then
    # An earlier month is a clock put right, not a new allowance: the sum goes on.
    if [[ $MONTH < $month ]]; then next_in=$((in + next_in)) next_out=$((out + next_out)); fi
    month=$MONTH in=$next_in out=$next_out next=''
  fi
fi
total=$((in + out))

mkdir -p "$(dirname "$STATE")"
{
  printf '%s %s %s %s %s %s\n' "$month" "$in" "$out" "$rx" "$tx" "$boot"
  [ -z "$next" ] || printf '%s %s %s %s\n' "$next" "$runs" "$next_in" "$next_out"
} > "$STATE.new"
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
