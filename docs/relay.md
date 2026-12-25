# Which relay?

A phone reaches its AIs through a relay. The published relay code only passes encrypted bytes on and does not look inside: TLS ends on the phone, which holds the key and its own certificate ([network-map.md](network-map.md)). However, the relay operator, or someone who has broken into the relay server or its DNS, could choose to get a new certificate for a phone's name and then read and control the connection from the middle ([security.md](security.md#what-the-relay-can-and-cannot-do)). If you do not want to trust an operator, [run your own relay on your own domain](#build-and-run-it-yourself).

| | Public relay `sp.log8.kr` (default) | Your own relay |
| --- | --- | --- |
| Setup | Nothing | AWS account, a domain, about 15 minutes |
| Cost | Free | A small Lightsail instance per month, billed to you |
| Who sees IP addresses and timing | The relay operator (SecondPhone maintainer) | Only you |
| Phone address | `https://<id>.sp.log8.kr/mcp` | `https://<id>.<your domain>/mcp` |
| Uptime | Shared, best effort | Yours to keep up |
| Limits | Per-phone and per-IP connection limits for everyone | Your own (`secondphone-relay -h`) |

**Pick the public relay** if you want to try SecondPhone or run one or two phones for yourself. Nothing to maintain.

**Pick your own relay** if you do not want to trust the operator, if you must not depend on a third party for availability, if your organisation forbids sending connection metadata to one, or if you run many phones. Moving later is possible, but each phone gets a new address and every AI must connect again.

## Deploy on AWS Lightsail

Needs the [AWS CLI](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html) signed in to your own account and a domain whose DNS you control.

```sh
secondphone relay deploy --aws --domain sp.example.com              # plan only: lists every aws call
secondphone relay deploy --aws --domain sp.example.com --yes        # create it
```

Options: `--region` (default `ap-northeast-2`), `--profile` (default `AWS_PROFILE` or `default`). What `--yes` does, in order:

1. `aws sts get-caller-identity`: shows which account will be billed.
2. `aws lightsail create-instances`: Ubuntu 24.04, bundle `nano_3_0`, with a boot script that installs the official Go toolchain, builds `secondphone-relay` from this repository's `main` and runs it under systemd as an unprivileged user.
3. `allocate-static-ip`, then `attach-static-ip` once the instance runs.
4. `put-instance-public-ports`: 443 for the relay and 22 for Lightsail's browser SSH.
5. `get-static-ip`: prints the address and records the relay in `~/.config/secondphone/relay-aws.json`.

Then:

1. At your DNS provider, create A records for `sp.example.com`, `relay.sp.example.com` and `*.sp.example.com` pointing at the static IP. Do not put a proxying CDN in front: the relay routes by TLS server name.
2. On each phone: SecondPhone → Settings → Network → **Relay address (host:port)** = `relay.sp.example.com:443`.
3. `secondphone relay status` shows the instance state and whether `relay.<domain>` answers. The relay obtains its own certificate on the first connection.
4. Connect your AIs to the new address: `secondphone connect --agent <name>`.

The boot script builds from `main`. To pin a version, or to update later, use `relay/deploy/deploy.sh` (next section).

## Update a running relay without dropping calls

```sh
relay/deploy/deploy.sh deploy   ubuntu@relay.sp.example.com -i ~/.ssh/key.pem   # build here, install, restart once
relay/deploy/deploy.sh rollback ubuntu@relay.sp.example.com -i ~/.ssh/key.pem   # back to the binary it replaced
```

`deploy` builds the relay from this checkout for the host's architecture, keeps the running binary as `/usr/local/bin/secondphone-relay.prev-<UTC time>`, installs [`secondphone-relay.socket`](../relay/deploy/secondphone-relay.socket) and the drop-in [`socket.conf`](../relay/deploy/socket.conf), restarts the service once and prints the relay's log from that restart (drain time, phones back online). `rollback` restores the newest backup; if that binary predates socket activation it removes the socket unit again so the old binary can bind port 443.

What a restart looks like with the socket unit:

1. systemd holds port 443, so the kernel queues new connections while the relay is down instead of refusing them.
2. On SIGTERM the relay stops accepting and waits, up to `-drain` (default 10s), until no forwarded connection is waiting for an answer: the client spoke last, or bytes moved in the last half second. Idle keep-alive connections and `GET /mcp` event streams do not hold it up and are closed; clients open them again.
3. It closes the phone tunnels and exits. The next relay takes the queued connections.
4. Phones reconnect after their first back-off step (1 second). A call for a phone that is not back yet waits for it, up to `-phone-wait` (default 10s), for any phone in the relay's first minute and for a phone that went offline less than a minute ago. Unknown names are still refused at once after that first minute.

Measured on 2026-12-21 with the real binaries on one machine (a phone stand-in, a call every 50 ms on a new connection, a 1-second call in flight at SIGTERM):

| | Calls failed | Call in flight | Slowest call | Phone back after |
| --- | --- | --- | --- | --- |
| Before (relay binds 443 itself, exits on SIGTERM) | 21 of 94 (about 1 s of calls) | Failed (EOF) | 21 ms | 1.0 s |
| After (socket unit, drain, wait for phone) | 0 of 105 to 109, five runs | Finished | 1.75 s | 1.0 s after the drain |

The production journals agree with the "before" row: on 2026-12-18 `sp.log8.kr` restarted at 07:57:34.84 and its phone was online again at 07:57:35.97.

The first `deploy` onto a host without the socket unit hands port 443 from the running relay to systemd, so that one restart behaves like the "before" row. Two instances never run at once, so the certificate cache (`-cache`) is never written by two processes.

## Which app versions a relay accepts

The relay speaks one tunnel protocol: ALPN `secondphone-tunnel/1` and handshake version `1` (`relay/internal/proto`). It refuses any other version with `unsupported version or key`. Every release so far (v0.1.0 to v0.3.3) and the Mac connector use exactly this, so any relay works with any released app, and updating the relay never needs an app update. The relay never sees MCP, OAuth or tools: those live on the phone and change only with the app.

If the protocol ever changes, the relay must keep accepting version 1 (and the old ALPN) for as long as phones that speak it are in use, and the app should offer the new ALPN first and fall back to the old one. Ship the relay first, then the app.

App updates themselves (how a phone gets a new version, and what it keeps) are described in [updates.md](updates.md).

## Remove

```sh
secondphone relay remove --aws          # plan
secondphone relay remove --aws --yes    # delete the instance and release the IP
```

Set phones back to `relay.sp.log8.kr:443` first, and delete the DNS records afterwards.

## Other hosts

Any Linux host with a public IP and port 443 works: run `secondphone-relay -domain <domain>` (see `relay/cmd/secondphone-relay`) and create the same three DNS records. With systemd, add the socket unit and drop-in from `relay/deploy/` so restarts drop no calls.

### Build and run it yourself

The public relay at `relay.sp.log8.kr` is free to use. To run your own, with Go installed:

```sh
cd relay
GOOS=linux GOARCH=amd64 go build -o secondphone-relay ./cmd/secondphone-relay
./secondphone-relay -domain sp.example.com -listen :443
```

Point `sp.example.com`, `relay.sp.example.com` and `*.sp.example.com` at the server as **DNS only**. A CDN proxy would end TLS in front of the phone, so don't use one. In the app, enter `relay.sp.example.com:443` under Settings → **Network** → **Relay address (host:port)** and tap **Save & Restart**. The phone's address changes to the new domain, so connect your assistants again. `relay/cmd/fakephone` checks a deployment end to end from any computer, with a staging certificate unless you add `-production`.

### Certificate limits

Each phone gets a certificate for its own name from Let's Encrypt. Let's Encrypt issues up to [50 new certificates per registered domain every 7 days](https://letsencrypt.org/docs/rate-limits/#new-certificates-per-registered-domain), one more every 202 minutes, for all phones on the relay together. Renewals do not count. Phones that already have a certificate are not affected when the limit is used up.

A new phone that meets the limit goes to a second authority, [Google Trust Services](https://pki.goog/), if its relay offers one. Otherwise, or if that fails too, it shows when it tries again and does so by itself.

- A reinstall that deletes the app's data makes a new name, and so uses one more. An update keeps the name and the certificate.
- The project's own relay, `relay.sp.log8.kr`, has a higher limit: Let's Encrypt raised `log8.kr` to at least 300 every 7 days in December 2026. A relay on your own domain starts at 50.
- Expecting more than about 40 new phones a week on your own domain? Ask for a higher limit with the form linked from that page, a few weeks ahead.
- A certificate is renewed where it came from. Only when that has not worked and fewer than 7 days are left does the phone ask the other authority.

**Offering the second authority.** Google gives an account only to someone who holds a one-time secret from a Google Cloud project. The relay opens one account of its own and orders for its phones. A phone sends a certificate request signed with its device key; the relay orders that phone's own name and refuses a request with any other. Google's check goes through the phone's tunnel and the phone answers it. The certificate's key stays on the phone, and the relay's account never reaches one. It is off unless you turn it on:

1. In a Google Cloud project of your own, enable the Public Certificate Authority API and make a service account with only the role `roles/publicca.externalAccountKeyCreator`. [Google's terms](https://pki.goog/repository/) apply to the certificates.
2. Give its key file to the relay with `-google-key-file` or `$SECONDPHONE_GOOGLE_KEY_FILE`, readable by the relay only. The relay refuses a file that every user can read. It uses the key once, to open its account, and keeps the account in `second-ca-account.json` in the `-cache` folder.
3. Point `-second-ca-file` at a file with the line `google`. The relay reads it on `SIGHUP` and every 30 s, so emptying the file turns the second authority off without a restart. Anything else in the file turns it off too. Off means no orders at all, renewals included: phones with a Google certificate keep it, and in its last 7 days ask Let's Encrypt.

Do not delete that project later: Google then ends the relay's account, and those phones cannot renew. To start over with another project, replace the key file and delete `second-ca-account.json`.

Google takes [100 orders an hour](https://docs.cloud.google.com/certificate-manager/docs/quotas) from one project. The relay stays below that: 50 an hour for new certificates and 30 an hour kept for renewals, so a rush of new phones does not hold up a renewal. New certificates are also limited to 3 an hour per IP, and a phone to 5 orders a day. An order that failed because of an outage at Google does not count for the phone.

### Files and the month's traffic

Files that AIs move with `phone_file` (app 0.4.18 and newer) pass through the relay unless the computer is on the phone's Wi-Fi. A hosting plan often has a monthly amount, and [Lightsail counts what comes in and what goes out](https://docs.aws.amazon.com/lightsail/latest/userguide/amazon-lightsail-faq-data-transfer-allowance.html), so a 1 GB file uses 2 GB of it.

With `-files-off-file /etc/secondphone-relay/files-off`, phones start no new file through the relay while that file exists. Make it to stop files, remove it to allow them; no restart. Phones ask at `https://relay.<domain>/files` (`on` or `off`) before a new transfer and keep the answer for a minute. Files already on their way finish. Nothing else changes: AIs go on working the phones, and files on the same Wi-Fi still go. If a phone cannot read the page, or the relay is older, files are allowed. If the relay itself cannot look for the file, it allows them too and says so in its log.

**Stop by itself at a monthly amount.** `relay/deploy/files-month.sh` adds up what the server received and sent and, at 800 GB, makes `files-off.month` next to your own `files-off`. It takes that one away a day into the next month and never touches yours. A restart of the server does not lose the sum. `deploy.sh` does not install it; once, on the server:

```sh
sudo install -D -m 755 files-month.sh /usr/local/lib/secondphone-relay/files-month.sh
sudo install -m 644 secondphone-files-month.service secondphone-files-month.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now secondphone-files-month.timer
```

Keep these files writable by root alone, as the commands leave them: root runs the script. Another amount: `LIMIT_GB=400` in `/etc/secondphone-relay/files-month.env`. It counts from its first run, so in the first month set it lower by what the server has used already. Bytes in and bytes out are kept apart in `/var/lib/secondphone-files-month/state`. When it cannot read something, it changes nothing and fails: `systemctl status secondphone-files-month` says why. It believes another month only after it has lasted a day (`NEW_MONTH_RUNS`, 288 runs): a clock that is wrong for less than that neither opens the files nor loses any of the sum, and needs no repair. AWS says that the allowance resets every month but not at which hour. The script uses the calendar month in UTC; the distance between 800 and the plan's 1,024 GB is there for that too.

Limits and abuse handling (defaults are in brackets):

| Flag | What it does |
|---|---|
| `-max-conns` [4096], `-max-conns-per-ip` [64] | Concurrent TCP connections, total and per client IP |
| `-max-streams` [64], `-max-streams-per-ip` [48] | Concurrent connections to one phone, total and from one IP |
| `-max-phones` [2000] | Phones online at once |
| `-registrations-per-ip-hour` [10] | New device keys accepted from one IP per hour |
| `-idle` [2m] | Close a forwarded connection after this long with no bytes |
| `-deny-file` | Blocked device IDs, one per line. Reloaded on `SIGHUP` and every 30 s; denied phones are cut off at once |
| `-files-off-file` [off] | [Stops new file transfers](#files-and-the-months-traffic) while it exists; everything else goes on |
| `-second-ca-file` [off], `-google-key-file` | The [second certificate authority](#certificate-limits). Its limits are fixed |
| `-abuse-email`, `-security-email` | Contacts on the page at `https://sp.example.com` and in its `/.well-known/security.txt` |

**Why 48 per IP.** One address is often many clients: an office or a school behind one NAT, or one computer with several AI sessions. Each session holds a connection or more while it works; with app versions up to v0.4.7 it also holds one the whole time, for its `GET /mcp` stream (later versions answer that with 405). The earlier default of 8 was used up on 2026-12-22 by one computer with more than ten sessions, and every new session was cut off. 48 stays below `-max-streams` (64), so one address cannot fill a phone; when a phone is full, a newcomer takes a slot from the address that holds the most: a connection that rests, or, if none there does, the one quiet longest. With nothing to take there, or with all 48 of its address in use, a newcomer takes the place of a connection of its own address that has rested for 10 seconds or more: the phone sent last and nothing came since. A call that waits for its answer and a file on its way are not resting, so they are never closed for this. If nothing rests, the newcomer is refused. It also stays below `-max-conns-per-ip` (64), which counts everything from an address, for all phones together and including the tunnels of phones on that network. At that limit no place is made, resting connections or not: it is checked before the relay knows which phone a connection is for, so the newcomer is refused until one of the 64 closes. If you raise `-max-streams-per-ip`, keep it below both.

**When a limit is reached** the relay closes the connection and logs which limit it was, with the time and the first six characters of the phone ID, never the IP address:

```
2026/12/22 16:28:33 limit reached -max-streams-per-ip phone nnwcwd…
2026/12/22 16:29:33 limit reached -max-streams-per-ip phone nnwcwd…: 251 more in the last 1m0s
```

The first refusal is logged at once and repeats are counted into one line a minute. The phone is left out when the relay does not know it, for example when the connection is refused before it names a phone. How often a resting connection was closed to make room for a new one is counted in a line of its own, for all phones together: `limit reached -max-streams, resting connections closed for new ones`.

The client sees a closed connection (`ECONNRESET` or EOF), not an HTTP 429 or 503. The relay cannot send one: TLS for a phone's name ends on the phone, and the relay has no certificate for that name.
