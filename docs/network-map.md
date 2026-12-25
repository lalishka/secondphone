# SecondPhone network map

The Android app and its embedded Go server are derived from DroidPod main, commit `67491aa1870cb50b9162a8364e072033bf85ef3d`. SecondPhone v0.1.0 replaces DroidPod's Tailscale transport with an outbound relay. This page maps the request path and names the code on each side of every boundary.

## Request path

```mermaid
flowchart LR
    A[MCP client] -->|TLS, SNI = phone host| B[Relay :443]
    B -->|raw TLS bytes over the phone's tunnel| C[Go server on the phone]
    C --> D[OAuth and MCP handlers]
    D --> E[Sealed local RPC]
    E --> F[Android accessibility and notification services]
    P[Phone] -.->|outbound tunnel, ed25519 proof| B
```

TLS from the MCP client ends at C, on the phone. The relay sees the server name and encrypted bytes.

## Relay (`relay/`)

| Code | Role |
| --- | --- |
| `cmd/secondphone-relay` | The relay binary. Flags: `-domain` (parent zone for phone names), `-control` (default `relay.<domain>`), `-listen` (default `:443`, ignored when systemd passes a socket), `-cache`, `-email`, `-max-streams` (default 64 public connections per phone), `-max-streams-per-ip` (default 48 of those from one IP), `-second-ca-file` and `-google-key-file` (the second certificate authority, off), `-drain` (default 10s: on SIGTERM, how long calls in flight may finish), `-phone-wait` (default 10s: how long a call waits for a phone that is reconnecting) |
| `deploy/` | `deploy.sh deploy\|rollback <host>`, the systemd socket unit and drop-in, and `files-month.sh` with its timer ([files and the month's traffic](relay.md#files-and-the-months-traffic)). A restart drops no calls ([relay.md](relay.md#update-a-running-relay-without-dropping-calls)) |
| `server/server.go` | Peeks the ClientHello and routes by SNI. Control host: terminates TLS with its own certificate; the tunnel ALPN opens a phone tunnel, anything else gets a short info page over HTTP/1.1. `<id>.<domain>`: pipes the raw bytes into that phone's yamux session, waiting up to `-phone-wait` for a phone that is reconnecting. Anything else is closed. `Shutdown` lets calls in flight finish, then closes every tunnel |
| `internal/proto` | Hello, challenge and proof messages. `DeviceID` is the first 26 base32 characters of the SHA-256 of the phone's ed25519 public key |
| `client/client.go` | Phone side. Dials the relay, proves the key, and returns a `net.Listener` that yields one connection per public connection. Reconnects until closed. The newest tunnel for a key replaces the older one |
| `client/cert.go` | Phone side. CertMagic obtains and renews the certificate for the phone's own name with TLS-ALPN-01 through the tunnel, from Let's Encrypt. No HTTP challenge. When the limit is used up it goes to the second authority, or returns the time to ask again and does not ask before it. Renews where the certificate came from |
| `client/second.go`, `client/order.go`, `server/secondca.go`, `internal/googleca` | The [second certificate authority](relay.md#certificate-limits), Google Trust Services. The phone sends a request for its own name; the relay (ALPN `secondphone-cert/1`) orders it with one account, within its limits, and the phone answers the check. Off by default |
| `cmd/fakephone` | Stands in for a phone to check a relay deployment end to end. Flags: `-relay`, `-domain`, `-state`, `-production` (a real certificate; the default is a staging one), `-second` (with `-production`: from the second authority) |

## Phone (`app/`)

| Code | Role |
| --- | --- |
| `tsfunnel/main.go` | Reads the environment the app sets, opens the state directory and the control API, and calls `serveRelay()` |
| `tsfunnel/relay_transport.go`, `serveRelay()` | Loads or creates `relay-device.key` exactly once, connects, checks that the relay assigned the hostname derived from that key, sets the public base URL, and serves HTTPS on the tunnel listener. Reports ready only when the tunnel is online and a certificate exists |
| `tsfunnel/files.go`, `files_tool.go`, `files_answer.go` | `phone_file`: one-time addresses `/file/<secret>`, and the door on the phone's Wi-Fi while a transfer is open ([security.md](security.md#files)) |
| `tsfunnel/limits.go` | Limits public connections (256), headers and request sizes |
| `tsfunnel/routes.go` | `/health`, OAuth metadata, registration and authorization. Issuer and endpoints come from the assigned public origin. `GET /mcp` answers 405 (`Allow: POST, DELETE`): the phone pushes nothing, so it offers no event stream, as [the MCP transport allows](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#listening-for-messages-from-the-server) |
| `tsfunnel/authorize.go`, `mcp*.go`, `scope.go`, `script_tools.go` | Pairing code, PKCE and Device Flow, tokens, scopes, MCP tools, scripts. All checks run on the phone |
| `android-app/.../TsSupervisor.java` | Starts the Go binary and passes `RELAY_ADDR`, the state directory, the local secret and the pause state |
| `android-app/.../RelayAddress.java`, `Prefs.java` | The relay address, default `relay.sp.log8.kr:443`, changed under Settings → Network |
| `android-app/.../TsEvents.java`, `MainUi.java` | Turn the Go server's events into what the app shows |

The Go server writes these events to logcat under the tag `SecondPhone`, prefixed `[tsfunnel]`. The setup CLI reads them: `RELAY_CONNECTING`, `RELAY_ONLINE`, `RELAY_OFFLINE`, `RELAY_READY`, `PUBLIC_BASE=<origin>`, `MCP_URL=<url>`, `CERT_PROVISIONING=relay`, `CERT_READY=relay`, `CERT_ERROR=<text>`.

## Android and Go process boundary

- `BridgeService.java` serves Android RPC on `127.0.0.1:19787`. `tsfunnel/control.go` serves Go-side control on `127.0.0.1:19788`. Both are loopback-only, and the relay tunnel carries only connections for the public HTTPS listener, so the relay cannot reach either.
- `LocalLink.java` and `tsfunnel/locallink.go` protect that link with a per-launch secret, AES-256-GCM and request/response binding.
- DroidPod and SecondPhone have different package IDs, private data directories, and loopback ports. Both accessibility services were bound on the same Galaxy S24+ during verification. Run phone-control tasks one client at a time to avoid competing inputs.
- Owner approval, scopes, pause, protected apps and lock-screen checks live in `App.authenticateBearer()`, `scope.go`, `script_policy.go` and Android `RpcDispatcher.java`.

## Setup CLI (`bin/`, `lib/`)

`secondphone doctor` and `secondphone setup` talk to the phone over `adb` only. They read the package state, secure settings, `dumpsys accessibility`, `dumpsys activity services` for SecondPhone's own accessibility service, `dumpsys notification` and the log events above, and call `GET /health` on the phone's public address. `setup` also grants permissions, launches the app, caches the MCP URL under `~/.config/secondphone/devices/` and registers Claude Code. Neither holds a token or calls MCP.

## Checks at the boundary

1. Unauthenticated `/health` returns only `{"ok":true,"service":"secondphone"}`.
2. OAuth metadata issuer and endpoints share the assigned public HTTPS origin.
3. Unauthenticated MCP is rejected with 401. Pairing grants only the approved scopes, and an authenticated `phone_status` succeeds.
4. The certificate served for the phone's host is issued to that host and its key is on the phone.
5. Reconnecting to the relay keeps the same hostname, tokens and pause state.
6. The relay cannot reach local control ports or other apps' loopback services.
