# SecondPhone network map

The Android app and embedded Go server are derived from DroidPod main, commit `67491aa1870cb50b9162a8364e072033bf85ef3d`. This build retains its Tailscale transport. The following identifies the replacement points for the outbound relay and the security boundaries to preserve.

## Existing request path

```mermaid
flowchart LR
    A[MCP client] --> B[Tailscale Funnel or Tailnet TLS]
    B --> C[Go HTTP server]
    C --> D[OAuth and MCP handlers]
    D --> E[Sealed local RPC]
    E --> F[Android accessibility and notification services]
    F --> G[Sealed local control API]
    G --> C
```

## Transport replacement points

| Location | Current behavior | Outbound relay integration |
| --- | --- | --- |
| `app/tsfunnel/main.go`, `main()` | Creates `tsnet.Server`, calls `srv.Up()`, sets `app.publicBase` from `Self.DNSName` | Connect the phone outbound and set the assigned public HTTPS origin |
| `main.go`, `listenFunnel()` and `listenTailnet()` | Creates `net.Listener` through `srv.ListenFunnel("tcp", ":443")` or `srv.ListenTLS("tcp", ":443")` | Implement a listener or equivalent stream adapter over the relay |
| `main.go`, `init()` and `warmCert()` | Registers Android ACME certificate handler and waits until the certificate is ready | Implement certificates and connection protection for the relay |
| `main.go`, `newPublicServer(app).Serve(limitListener(ln, maxPublicConns))` | Runs an HTTP server with the existing handler and a connection limit | Preserve the HTTP handler boundary when replacing the transport |
| `app/tsfunnel/limits.go` | Enforces connection, header and request limits and preserves connection TLS state | Retain limits and verified TLS information; reject untrusted claims from client headers |
| `app/tsfunnel/routes.go` | Health, OAuth metadata, registration and authorization endpoints | Derive issuer and endpoints from the assigned public origin |
| `main.go`, `App.ServeHTTP`, `mcp.go`, `device.go` | OAuth PKCE/Device Flow, MCP JSON-RPC, SSE | Retain token and permission checks on the phone |
| `app/tsfunnel/watchdog.go`, `netstate.go` | Tailscale connectivity, network transitions and reconnection | Monitor relay connection state and recover after network changes |
| `main.go`, `setupAndroidNetworkEnv()`, `netmon.RegisterInterfaceGetter` | Supplies Android DNS/CA paths and network interface information | Keep the DNS and CA requirements for outbound HTTPS; assess removal of Tailscale-specific interface handling |
| `app/tsfunnel/webhook.go`, `setTailnet()` | Provides separate Tailnet dialing and peer discovery for webhooks | Preserve general HTTPS webhook policy and SSRF protection if webhooks are retained |

## Android and Go process boundary

`app/android-app/src/dev/sweetheart/secondphone/TsSupervisor.java` launches the embedded Go binary and passes `TS_HOSTNAME`, `TS_MODE`, `TS_STATE_DIR`, `LOCAL_RPC_URL`, `LOCAL_CONTROL_ADDR`, `LOCAL_SECRET`, the persisted pause state and Android network data. `TsEvents.java` applies lifecycle events to `BridgeState`; `MainUi.java` displays them. The relay must supply a trusted public origin, a ready indication, disconnected state, and any required pairing or sign-in events.

- `BridgeService.java` uses 127.0.0.1:18787 for Android RPC. `tsfunnel/control.go` uses 127.0.0.1:18788 for Go-side control. Both are loopback-only.
- Preserve the per-launch secret, AES-256-GCM encryption and request/response binding in `LocalLink.java` and `tsfunnel/locallink.go`. Keep the local control API inaccessible from the relay.
- DroidPod and SecondPhone use distinct package IDs and app data directories but currently use the same fixed loopback ports. Assign separate ports or serialize service runs before enabling both on one phone. The installation verification does not start SecondPhone or enable its permissions.
- Preserve owner approval, scopes, pause, protected apps and lock-screen checks in `App.authenticateBearer()`, `scope.go`, `script_policy.go` and Android `RpcDispatcher.java`.
- The relay needs a design for authenticated endpoint ownership, protected public HTTPS, connection bounds and cancellation/retry/duplicate handling. Long-lived access tokens and phone pairing codes should remain private.

## Verification at the replacement boundary

1. Unauthenticated `/health` returns only `{"ok":true,"service":"secondphone"}`.
2. OAuth metadata issuer and endpoints share the assigned public HTTPS origin.
3. Unauthenticated MCP is rejected. Device Flow or PKCE S256 pairing grants only the approved scopes, and an authenticated `phone_status` succeeds.
4. Reconnection preserves phone-local token state, and pause/revoke remain effective across reconnects.
5. The relay cannot reach local control ports or other apps' loopback services.
