<div align="center">

# SecondPhone

**Give your AI a second phone.**
Turn a spare Android phone into a phone your AI assistant can see and use: open apps, read the screen, tap, type, and reply to notifications.

No root. No PC left running. No Tailscale account.

[한국어 안내](README.ko.md) · [How it works](#how-it-works) · [Install](#install) · [Connect your AI](#connect-your-ai) · [Security](#security)

</div>

---

## What it does

Install one app on a spare Android phone. SecondPhone gives that phone a private HTTPS address that speaks [MCP](https://modelcontextprotocol.io), so any MCP-capable assistant can use it:

- **Claude** (Claude Code, Claude Desktop)
- **Meta Muse**
- **Pickle**
- anything else that connects to a remote MCP server

Ask your assistant things like:

> "Open KakaoTalk and send 'running 10 minutes late' to my self-chat."
> "What notifications did I miss? Reply 'thanks' to the last one."
> "Open the Calculator and compute 321 × 654."

The phone runs on Wi-Fi by itself. Your laptop can be off.

## How it works

![How SecondPhone keeps your phone private](docs/images/how-it-works.png)

1. **The phone dials out first.** It opens a connection to a small relay server. No router settings, no port forwarding, no VPN account.
2. **Your AI sends a sealed request.** It goes to the phone's own address, `https://<phone-id>.sp.log8.kr`.
3. **Only the phone can open it.** The phone gets its own HTTPS certificate (Let's Encrypt, with ZeroSSL as a fallback). The private key never leaves the phone, so the relay passes along locked boxes it cannot read.

The relay routes by the name on the envelope (TLS SNI) and never decrypts traffic. You can run your own relay with one binary. See [Self-hosting the relay](#self-host-the-relay).

## Install

You need an Android 9+ phone you don't use for anything else. A factory-reset spare is ideal.

### Option A: USB, one command (recommended)

Plug the phone into a Mac or Linux computer with USB debugging on, then run:

```sh
npx github:sweetheart-dev/secondphone setup
```

That one command:

- downloads the latest SecondPhone APK and checks its SHA-256
- installs it
- turns on every permission over USB, including accessibility and notification access, so you don't tap through Android settings
- checks that accessibility is really connected, not just "on"
- waits until the phone is online and prints its MCP address
- registers the phone with Claude Code, if it is installed

When it finishes, unplug the phone. Run `npx github:sweetheart-dev/secondphone doctor` at any time to see what is working.

> **Turn on USB debugging:** open Settings → About phone → Software information and tap **Build number** 7 times. Then go to Settings → Developer options and turn on **USB debugging**. When the phone asks, tap **Allow**.

### Option B: No computer (about 6 taps)

1. On the phone, download `secondphone-vX.Y.Z.apk` from [Releases](https://github.com/sweetheart-dev/secondphone/releases/latest) and install it.
2. Open SecondPhone. It walks you to each setting. Turn on **Allow restricted settings**, **Accessibility**, and **Notification access**.
3. Wait for **Online**. The app shows your MCP address.

Android does not let any app grant itself these permissions, so they must be turned on once by hand.

## Connect your AI

The app shows your phone's MCP address: `https://<phone-id>.sp.log8.kr/mcp`.

| Assistant | How |
|---|---|
| **Claude Code** | `setup` does it for you, or run `claude mcp add --transport http secondphone <MCP address> -s user`, then `/mcp` → **secondphone** → **Authenticate** |
| **Meta Muse** | Add a connector with the MCP address and approve **read + control** |
| **Pickle** (or any chat agent) | In the app, tap **Copy setup prompt** and paste it into the chat. The agent connects itself and shows you a link to approve |

Every new connection must be approved with the **6-digit pairing code** shown on the phone's screen. Someone who knows the address still can't connect without it.

## Speed

We timed the same task, sending a KakaoTalk message to a self-chat, on a Galaxy S24+:

| Assistant | Time | Why |
|---|---|---|
| Meta Muse | **~27 s** | sent one script with 18 steps |
| Pickle | **~121 s** | 13 separate tool calls |

Most of the time goes to the AI thinking between steps, not the phone. Batched scripts make a big difference. Built-in one-shot recipes such as `kakao_send` are next on the roadmap.

## Security

SecondPhone gives an AI full control of a phone. Treat it like that.

- **Use a dedicated phone.** Sign in only to accounts you are willing to let an AI use.
- **End-to-end TLS.** The relay never sees requests, screens or messages.
- **Pairing on the phone.** New clients need the 6-digit code shown on the phone. Revoke them in the app anytime.
- **Protected apps.** Mark banking, wallet and password apps as protected, and the AI cannot open them.
- **Pause.** One tap in the app stops all control.
- **Platform rules.** Automating apps like Instagram or KakaoTalk may break their terms. Go slow and act like a person.

Read the full model in [docs/security.md](app/docs/security.md). Report vulnerabilities privately, as [SECURITY.md](app/SECURITY.md) describes.

## Self-host the relay

The public relay at `relay.sp.log8.kr` is free to use. To run your own:

```sh
cd relay
GOOS=linux GOARCH=amd64 go build -o secondphone-relay ./cmd/secondphone-relay
./secondphone-relay -domain sp.example.com -listen :443
```

Point `relay.sp.example.com` and `*.sp.example.com` at the server as **DNS only**. A CDN proxy would decrypt traffic, so don't use one. In the app, change the relay address under Settings. `relay/cmd/fakephone` checks a deployment end to end from any computer.

## Repository layout

| Path | What |
|---|---|
| `app/` | Android app and the Go server that runs on the phone |
| `relay/` | Pass-through relay server, plus the phone-side tunnel and certificate client |
| `bin/`, `lib/` | `secondphone` setup CLI |
| `docs/` | Design notes and images |

## Roadmap

- One-shot recipes for popular apps (`kakao_send`, `kakao_read`, Instagram, Naver)
- Volume-key emergency stop
- Approve new connections with a button on the phone (no code to type)
- Faster screen reading and an optional Shizuku mode

## Credits

SecondPhone started from [DroidPod](https://github.com/HyunSeob/droidpod) by HyunSeob (MIT). Its accessibility bridge, MCP tools and OAuth flow are the foundation of this app. We replaced the Tailscale transport with a pass-through relay and phone-owned certificates, and added the one-command setup.

## License

[MIT](LICENSE)
