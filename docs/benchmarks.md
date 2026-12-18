# Benchmarks

## 2026-12-18: DroidPod and SecondPhone on the same phone, Wi-Fi

One phone ran both apps at the same time. One Mac measured both from the same network in one seven-minute run (05:55–06:02 UTC). Raw samples: [`benchmarks/2026-12-18-wifi.csv`](benchmarks/2026-12-18-wifi.csv), 510 rows, 0 errors.

All times are milliseconds of wall-clock time measured on the Mac. They include the network, so they describe this Mac, this phone and this hour, not the two transports in general.

### Summary

- Against DroidPod's public Funnel address, SecondPhone was faster in every measurement. Median `/health` on a new connection was 86 ms against 744 ms, and median `phone_status` on a new connection was 193 ms against 860 ms.
- Against DroidPod reached directly over the tailnet, SecondPhone was close on new connections and slower when the client kept its connection open: `phone_status` 165 ms against 113 ms, `/health` 104 ms against 53 ms.
- The reason for the second result is that SecondPhone v0.1.0 closed the connection after every response, so each request paid for a new TCP connection and TLS handshake. DroidPod kept connections open on both of its paths. See [Connection reuse](#connection-reuse).
- That was a bug in the relay client and it is fixed. A second run with the fix is under [Keep-alive after the relay fix](#2026-12-18-keep-alive-after-the-relay-fix).

### Setup

| | |
| --- | --- |
| Phone | Galaxy S24+ (SM-S926N), Android 17, on Wi-Fi, USB powered, battery 100%, screen on, Samsung Calculator in the foreground for the whole run |
| Apps | DroidPod 0.8.1 and SecondPhone 0.1.0, both installed, both with their accessibility service enabled |
| Client | A Mac on Wi-Fi. Tailscale was running on the Mac and its account was on the phone's tailnet |
| Pairing | One temporary client per app, paired with Device Flow (RFC 8628) and scope `phone:read`. Both were revoked in the apps after the run, and their tokens then returned 401. Existing clients were left as they were |
| Protocol | TLS 1.3 and HTTP/1.1 on all three paths. TLS ends on the phone in every case |
| Network | Wi-Fi only. No LTE or hotspot run was made |

Three paths were measured. The CSV names them in the `backend` column.

| `backend` | Path | How the Mac reached it |
| --- | --- | --- |
| `secondphone-relay` | Mac → SecondPhone relay → phone's outbound tunnel → phone | System resolver, `<device-id>.sp.log8.kr` |
| `droidpod-funnel` | Mac → Tailscale Funnel ingress → tailnet → phone | The phone's `ts.net` name pinned to one of its public addresses, as a client outside the tailnet would get it |
| `droidpod-tailnet` | Mac → tailnet → phone | System resolver. On this Mac, MagicDNS answered with the phone's tailnet address, and Tailscale reported a direct connection |

The third path exists because the Mac is on the phone's tailnet. Left alone, the Mac never uses Funnel for this name. `droidpod-funnel` is the like-for-like comparison with SecondPhone, since both are reachable from anywhere. `droidpod-tailnet` shows what a client inside the tailnet gets.

### Method

- **Order.** Each measurement ran in rounds. A round took one sample from each path, and the path that went first rotated every round. Samples were 0.3 s apart.
- **`policy` = `fresh`.** Every sample opened a new TCP connection and did a full TLS handshake with no session resumption. The time includes both.
- **`policy` = `keepalive`.** One connection per path was opened beforehand and offered for reuse. Before each request the client dropped the connection if the server had already closed it, as pooling HTTP clients do, and opened a new one inside the timed section. The `connection` column records what happened: `reuse` or `new`.
- **`/health`, fresh and TLS establishment.** One `curl --http1.1` process per sample against `/health`. `dns_ms` is `time_namelookup`, `tcp_ms` is `time_connect − time_namelookup`, `tls_ms` is `time_appconnect − time_connect`, and `tls_done_ms` is `time_appconnect`, the time from start until the handshake finished. For `health` rows `time_ms` is `time_total`. For `tls_establish` rows `time_ms` equals `tls_done_ms`. The two operations are separate sets of 30 samples.
- **`/health` keepalive and MCP tools.** A Python `http.client` connection with `TCP_NODELAY`. `time_ms` runs from just before the request is sent, or before the connection is opened if one is needed, until the whole response body has been read.
- **MCP calls.** `initialize` and `notifications/initialized` ran once per path before timing. Each sample is one `tools/call` POST to `/mcp` with a bearer token and empty arguments. Both apps expose the tools under the same names, `phone_status` and `phone_screenshot`. A sample counts as `ok` only if HTTP returned 200, the JSON-RPC response had a result, the tool did not report an error, and the content held text (`phone_status`) or an image (`phone_screenshot`). `phone_release` was called on each path at the end.
- **Statistics.** Median is the mean of the two middle values. p95 is nearest rank: the 29th of 30 sorted samples, or the 19th of 20.
- **Not recorded.** Tokens, codes, response contents and screenshots. For screenshots the CSV has only the time, the HTTP status and the response size.

### Results

Median / p95 in ms. Every cell had 0 errors.

#### `/health`, 30 samples per path

| Policy | SecondPhone relay | DroidPod Funnel | DroidPod tailnet |
| --- | --- | --- | --- |
| fresh | 86 / 273 | 744 / 2977 | 131 / 204 |
| keepalive | 104 / 176 (0 of 30 reused) | 167 / 308 (30 of 30 reused) | 53 / 98 (30 of 30 reused) |

#### `phone_status`, 20 samples per path

| Policy | SecondPhone relay | DroidPod Funnel | DroidPod tailnet |
| --- | --- | --- | --- |
| fresh | 193 / 263 | 860 / 1273 | 227 / 336 |
| keepalive | 165 / 245 (0 of 20 reused) | 228 / 584 (20 of 20 reused) | 113 / 178 (20 of 20 reused) |

Response size: 2072 or 2073 bytes from SecondPhone, 2122 or 2123 bytes from DroidPod.

#### `phone_screenshot`, 20 samples per path

| Policy | SecondPhone relay | DroidPod Funnel | DroidPod tailnet |
| --- | --- | --- | --- |
| fresh | 574 / 716 | 1981 / 6972 | 590 / 701 |
| keepalive | 590 / 755 (0 of 20 reused) | 1053 / 1526 (20 of 20 reused) | 544 / 682 (20 of 20 reused) |

Response size: about 70 kB on all three paths (JPEG as base64 inside JSON). Six of the 120 responses were about 54 kB.

#### TLS establishment, 30 samples per path

| | SecondPhone relay | DroidPod Funnel | DroidPod tailnet |
| --- | --- | --- | --- |
| DNS lookup | 3 / 8 | pinned, not measured | 3 / 5 |
| TCP connect | 7 / 53 | 37 / 86 | 34 / 218 |
| TLS handshake | 49 / 128 | 723 / 1661 | 84 / 316 |
| Start until handshake done | 77 / 380 | 837 / 1967 | 131 / 456 |

The 30 fresh `/health` samples carry the same three fields and agree: TLS handshake 55 / 202, 569 / 2795 and 81 / 123.

### Connection reuse

SecondPhone closed every connection right after its response. In a separate check, the client read end-of-stream 3 ms after a `/health` response, and the response had no `Connection: close` header. `curl` with two URLs on one command line opened two connections to SecondPhone and one to DroidPod. So under the `keepalive` policy all 70 SecondPhone samples used a new connection, and all 140 DroidPod samples reused one.

This is why SecondPhone is slower than `droidpod-tailnet` under `keepalive`. On SecondPhone, `keepalive` and `fresh` medians are about the same (165 and 193 ms for `phone_status`), which is what paying a handshake each time looks like. On DroidPod's tailnet path, reuse cut the median from 227 to 113 ms.

The cause was not investigated here. The public HTTP server code is shared with DroidPod, which keeps connections open under Tailscale, so the difference is somewhere on the relay tunnel path. If SecondPhone kept connections open, its `keepalive` numbers would drop by up to the time it takes to establish a connection, 77 ms at the median. That figure is an estimate from the TLS table, not a measurement.

### Other differences and likely causes

- **Funnel's TLS handshake was slow and uneven**: median 723 ms, p95 1661 ms, against 49 ms and 128 ms through the SecondPhone relay. TCP connect to the Funnel ingress took a median of 37 ms, so most of the time went to the handshake, which travels on to the phone. How Funnel carried it from the ingress to the phone was not looked at.
- **Funnel stayed slower after the handshake.** With a reused connection, `phone_screenshot` took a median of 1053 ms on Funnel and 544 ms on the tailnet path. The same app on the same phone answered both, so the extra time is in the path.
- **The relay was near.** TCP connect to the SecondPhone relay took a median of 7 ms. The results depend on where the client is relative to the relay.
- **`phone_screenshot` took about the same time** on SecondPhone and on DroidPod's tailnet path, between 544 and 590 ms at the median under either policy. A handshake is a small share of a call that long.

### Limits

- One run on one network, with 20 or 30 samples per cell. A p95 over 20 samples is the second-highest value. Small differences, such as 574 against 590 ms, are within the noise.
- Wi-Fi only. No LTE or hotspot run was made, so nothing here describes mobile networks.
- The phone was on Wi-Fi, possibly the same network as the Mac. That favours the direct tailnet path.
- Both apps ran at once on one phone with separate loopback ports (see [network-map.md](network-map.md)). Every call succeeded on both, but each app may behave differently when it runs alone.
- DroidPod 0.8.1 and SecondPhone 0.1.0 are different builds. SecondPhone is derived from DroidPod's main branch, not from 0.8.1, so app-side differences are mixed in with transport differences.
- The Funnel address was pinned to one of the name's two public addresses, so DNS time on that path was not measured. On the other two paths the lookup was probably answered from the system cache.
- Requests ran one at a time. Nothing here covers concurrent calls, the long-lived `GET /mcp` stream, tools that control the phone, or a phone that is locked or has its screen off.
- The scripts are not in the repository. The CSV and the method above are enough to recompute every number in the tables.

### CSV columns

| Column | Meaning |
| --- | --- |
| `utc` | When the sample finished, to the second |
| `backend` | `secondphone-relay`, `droidpod-funnel` or `droidpod-tailnet` |
| `condition` | Client network. `wifi` in every row |
| `operation` | `health`, `tls_establish`, `phone_status` or `phone_screenshot` |
| `seq` | Round number within the operation and policy, starting at 1 |
| `policy` | `fresh` or `keepalive`, as described under Method |
| `connection` | `new` or `reuse`: what the request actually used |
| `time_ms` | The measured time for the operation |
| `status`, `error_class` | `ok`, or `error` with a class such as `timeout`, `tls_error`, `http_503` or `tool_error` |
| `http_status` | HTTP status code |
| `dns_ms`, `tcp_ms`, `tls_ms`, `tls_done_ms`, `ttfb_ms` | `curl` timings, only on `fresh` `health` and `tls_establish` rows. `ttfb_ms` is `time_starttransfer` and is only on `health` rows |
| `response_bytes` | Size of the HTTP response body. Empty on `tls_establish` rows |

## 2026-12-18: Keep-alive after the relay fix

The first run above found that SecondPhone closed every connection after its response. The cause was in the relay client on the phone: a read deadline on the tunnel stream returned yamux's own timeout error, which Go's TLS layer does not recognise as a deadline, so it treated the connection as broken. Go's HTTP server uses such a deadline to interrupt its own background read between requests, and that ended the connection. Commit `79c9b37` maps the error to `os.ErrDeadlineExceeded`. The relay server did not change.

The `keepalive` half of the benchmark was repeated with a patched build, in one run of about two minutes (06:15–06:17 UTC), 13 minutes after the first run ended. Raw samples: [`benchmarks/2026-12-18-wifi-keepalive-fixed.csv`](benchmarks/2026-12-18-wifi-keepalive-fixed.csv), 210 rows, 0 errors. The columns are the same as above.

### Build

| | |
| --- | --- |
| App source | `app/` at tag `v0.1.0` (`950d5dc`) |
| Relay source | `relay/` at `79c9b37`. Against `950d5dc` it differs only in `relay/client/client.go`, `relay/client/stream.go` and `relay/relay_test.go` |
| How it was built | Both trees exported with `git archive` into an empty directory outside the repository, then the documented commands: `CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -ldflags="-s -w"` (Go 1.27.4) and `android-app/build.sh` with the release key |
| Result | `dev.sweetheart.secondphone` 0.1.0, version code 1, same signing certificate as the published v0.1.0. Compared with the published APK, only `lib/arm64-v8a/libtsfunnel.so` differs. APK SHA-256 `d97b94e4937ccfa62dbf18f9ffc8f88a3a434cc60362b664221c0970eb0d0e1a` |
| Install | `adb install -r` over the published build, app data kept. The phone kept its address and certificate, and its existing client stayed paired |

Everything else was as in the first run: the same phone, Mac and Wi-Fi, DroidPod 0.8.1 unchanged, Samsung Calculator in the foreground, one new temporary `phone:read` client per app, both revoked afterwards (their tokens then returned 401). The method is the `keepalive` method above. The client was rewritten for this run, since the first script was not kept; run over the first CSV, the statistics code reproduces the first run's table.

### Results

Median / p95 in ms, with the number of samples that reused the connection. Every cell had 0 errors.

| Operation | SecondPhone relay, before | SecondPhone relay, after | DroidPod Funnel | DroidPod tailnet |
| --- | --- | --- | --- | --- |
| `/health`, 30 samples | 104 / 176 (0 of 30) | 69 / 125 (30 of 30) | 161 / 629 (30 of 30) | 52 / 110 (30 of 30) |
| `phone_status`, 20 samples | 165 / 245 (0 of 20) | 157 / 222 (20 of 20) | 275 / 818 (20 of 20) | 148 / 218 (20 of 20) |
| `phone_screenshot`, 20 samples | 590 / 755 (0 of 20) | 549 / 608 (20 of 20) | 937 / 1648 (20 of 20) | 555 / 617 (20 of 20) |

The "before" column is from the first run. The two DroidPod columns are from this run.

- **Reuse works.** All 70 SecondPhone samples reused the one connection opened before timing. In the first run none did.
- **`/health` got faster**: median 104 ms to 69 ms. The 35 ms saved is less than the 77 ms estimated above from the TLS table.
- **The tool calls moved less than the run-to-run noise.** `phone_status` went from 165 to 157 ms on SecondPhone, while DroidPod's tailnet path, which did not change, went from 113 to 148 ms between the two runs. `phone_screenshot` went from 590 to 549 ms on SecondPhone and from 544 to 555 ms on DroidPod's tailnet path.
- **Against DroidPod in this run**, SecondPhone was 17 ms slower than the direct tailnet path on `/health` (69 against 52 ms), about level with it on both tools, and faster than Funnel on everything.

### Limits of this run

- One run with 20 or 30 samples per cell, on Wi-Fi only. The `fresh` policy and TLS establishment were not repeated.
- SecondPhone's `phone_status` response was 1404 or 1405 bytes here and 2072 or 2073 bytes in the first run. Response contents are not recorded, so the reason is not known. DroidPod's was 2122 or 2123 bytes in both runs.
- Screenshot responses were about 64 kB on all three paths, against about 70 kB in the first run.

## 2026-12-18: Saved recipes (`kakao_send`, `kakao_read`, `notification_summary`)

**Historical results, before the KakaoTalk safety revision.** After the repeated tests on 2026-12-18, a development account received an Open Chat usage restriction. The causal link is unknown. KakaoTalk live testing was stopped permanently in this development environment. The subsequent restrictions are mock-tested only, so these measurements do not estimate the current restricted code. See [Know the risks](../README.md#know-the-risks).

One phone: Galaxy S24+ (SM-S926N), Android 17, SecondPhone 0.1.0, KakaoTalk 26.11.0 with the Korean interface, Wi-Fi, through the public relay. Every message went to the owner's chat with themselves (`self: true`).

### Summary

- The script part is short: about 5 s to send, 2.6 s to read the chat with yourself, 0.05 s for the notification summary.
- With one-time site permission, the successful Meta Muse requests took 46.8 to 111.7 s until the message was seen in the chat (trial 5 was observed within an interval), and 2 of 7 requests sent nothing. **The 5-second goal is not met end to end.** Almost all of that time passes before and between Muse's requests to the phone, not in the script.

### Script time on the phone

`duration_ms` as reported by the phone for one `phone_run_script` call of the saved script.

| Recipe | Path | Runs | Median | Range |
|---|---|---:|---:|---|
| `kakao_send` | chat with yourself, opened from the chat list | 5 | about 5 s | 4.6 s (one direct run) and four Muse runs read from the app log at one-second resolution, 5 s each |
| `kakao_read` | chat with yourself, opened from the chat list | 5 | 2,607 ms | 2,570 to 2,797 ms |
| `kakao_read` | any room, found through chat search | 3 | 5,757 ms | 5,536 to 5,985 ms |
| `notification_summary` | reads held notifications only | 5 | 47 ms | 23 to 52 ms |

Seen from the calling computer, each call took 50 to 100 ms more than the phone reported.

### From a request in Meta Muse to the message in the chat

Each trial was one typed request to Muse to run the saved `kakao_send` with a different short text. The time runs from sending that request until the new message was seen in the chat on the phone's screen. Request times and the on-screen check were recorded using the prompt-send timestamp and screen observations; the phone columns come from the app's own log (one-second resolution).

| Trial | Result | Request to message on screen | First request reaches the phone | `tools/call` reaches the phone | Script finished |
|---:|---|---:|---:|---:|---:|
| 1 | sent | 111.7 s | not kept | not kept | not kept |
| 2 | nothing sent (`search_unavailable`) | | | | |
| 3 | sent | 74.4 s | +41 s | +68 s | +73 s |
| 4 | sent | 46.8 s | +15 s | +39 s | +44 s |
| 5 | sent | between 46.6 and 79.3 s | +13 s | +41 s | +46 s |
| 6 | nothing sent (Muse never called the script) | | | | |
| 7 | sent | 57.5 s | +24 s | +50 s | +55 s |

- Trials 1 and 2 ran an earlier version of the script. Trial 2 failed because that version typed the room name into a hidden field of KakaoTalk's search screen; this was fixed before trial 3.
- Trial 5 was first checked while the text was still in the input field and next checked 33 s later, so only an interval is known. The script reported `confirmed: false` because it then waited only 2 s for the message to appear; it now waits up to 5 s.
- In trial 6 the phone received one MCP request and no `tools/call`. Nothing was typed or sent.
- In trials 3, 4, 5 and 7 the phone received exactly three MCP requests, 12 to 14 s apart, the third being the `tools/call`. During every trial Muse also asked its user to approve six "connect" prompts. The phone log does not identify the methods of the first two requests. The later experiment below tested remembering the approval.

### Limits

- One phone, one network, one day, one KakaoTalk version, Korean interface only.
- Five sends and seven Muse trials are too few for percentiles. The Muse times depend on how fast a person tapped its approval prompts.
- The chat-search path was timed for reading only. No message was sent through it to any room other than the chat with yourself.
- With `self: true` the script opens the marked row on the chat list. If that row is scrolled off the first screen it falls back to search, which is the slower path above.

### Muse remembered-site permission comparison

Two more self-chat sends used the final approved saved script on the same phone. Muse offered “Once” and “Always allow this site” for CONNECT to the phone. The second choice explicitly covers `log8.kr` and all of its subdomains; it was selected for this comparison. This is a Muse setting, separate from the phone's OAuth approval and script policy.

| Measurement | Time | Result |
|---|---:|---|
| Saved recipe alone, from the server log on trial 9 | 4.24 s | One script run, 16 internal operations, sent |
| Muse prompt to message, trial 8 | 21.39 s | One remembered-site permission selection at +13.86 s, message visible +7.53 s later |
| Muse prompt to message, trial 9 | 10.45 s | Permission already remembered, no additional approval prompts, message visible |

In trial 9 the three POST `/mcp` requests reached the phone at +2.99 s, +3.93 s and +4.83 s. The third called `phone_run_script`, which finished at +9.07 s. With one-time site permission, the corresponding requests were 12 to 14 seconds apart. Both modes executed the recipe once. The approval prompts account for much of the difference; this comparison has only one successful trial in each remembered-permission condition and does not establish a typical end-to-end time.
