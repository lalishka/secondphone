<div align="center">

# SecondPhone

[![Android 8.0+ arm64](https://img.shields.io/badge/Android-8.0%2B%20%C2%B7%20arm64-3DDC84)](docs/install.md) [![Latest release](https://img.shields.io/github/v/release/sweetheart-dev/secondphone?sort=semver)](https://github.com/sweetheart-dev/secondphone/releases/latest)

**Give your AI a second phone.**
Your AI opens apps, reads the screen, taps, types and replies on an Android phone you choose.

<img src="docs/images/hero.webp" width="100%" alt="A small robot taps the screen of a smiling phone; a chat, a notification and a calculator pop out of it">

No root · No PC left running · No extra account

[한국어](README.ko.md) · [Install](#install-in-3-steps) · [Connect an AI](#connect-your-ai) · [Block apps](#block-apps) · [Stuck?](#stuck) · [Know the risks](#know-the-risks)

</div>

## Start here

Plug your phone into your computer and paste this to Claude Code, Codex or agy:

```text
Set up SecondPhone on my phone: https://github.com/sweetheart-dev/secondphone
```

It asks which AI should use the phone, then walks you through the rest. Rather do it yourself? Three steps:

## Install in 3 steps

<img src="docs/images/steps.en.webp" width="100%" alt="Three steps: 1 Plug in, 2 Run, 3 Approve">

You need an Android 8.0+ phone (arm64), a USB **data** cable, and a Mac or Linux computer with [Node.js](https://nodejs.org) 20+.

Android 8.0 and 8.1 need SecondPhone 0.5.0 or later. On Android 8 through 10, tap **Enable screenshots** on Home after each restart or pause. Remote locking needs Android 9 or later.

For [0.5.0](docs/releases/v0.5.0.md) we tested one physical phone, a Galaxy S7 (SM-G930S, Android 8.0). We tested 8.1 with Robolectric only.

### 1. Plug in

1. On the phone: Settings → About phone (Galaxy: → Software information) → tap **Build number** 7 times.
2. Settings → **Developer options** (Pixel: under System) → turn on **USB debugging**.
3. Connect the cable, unlock the phone, tick **Always allow from this computer** and tap **Allow**.

### 2. Run

```sh
npx -y github:sweetheart-dev/secondphone#v0.6.1 setup --usb --agent claude
```

Another AI? Replace `claude` with a name from [the table](#connect-your-ai).

### 3. Approve

In Claude Code type `/reload-plugins`, then `/mcp` → **secondphone** → **Authenticate**. In the browser page that opens, press **Approve on the phone instead**. The cable approves it, so leave it in until then (30 minutes).

Done. Unplug the phone and keep it charged and online; the computer can be off.

## Try it

Say it in your own words:

> "Open the Calculator and compute 321 × 654."
>
> "What notifications did I miss? Reply 'thanks' to the last one."
>
> "Open KakaoTalk and send 'running 10 minutes late' to my self-chat."

## Connect your AI

Every AI uses the same address (Home tab → **MCP URL**) and is approved once.

| AI | `--agent` | After setup |
|---|---|---|
| [Claude Code](docs/agents/claude.md) | `claude` | `/reload-plugins`, then `/mcp` → Authenticate |
| [Codex](docs/agents/codex.md) | `codex` | `codex mcp login secondphone`, then a new session |
| [agy](docs/agents/agy.md) | `agy` | Start a new session |
| [Meta Muse](docs/agents/muse.md) | `muse` | Add a custom connector with the MCP URL |
| [ChatGPT](docs/agents/chatgpt.md) | `chatgpt` | Add a custom connector with the MCP URL |
| [Gemini](docs/agents/gemini.md) | — | Add a custom connector with the MCP URL |
| [Claude app (Duet)](docs/agents/duet.md) | `duet` | Add a custom connector with the MCP URL |
| [Pickle](docs/agents/pickle.md) | `pickle` | Paste the setup prompt from the phone |

Another client works too if it supports remote MCP servers with OAuth. Codes, read-only access and manual setup: [docs/agents](docs/agents/README.md). More than one phone: [the first phone is the hub](docs/several-phones.md).

## Block apps

<img src="docs/images/blocked-apps.en.webp" width="100%" alt="Phone, settings, chat, camera, calendar and music are allowed; one banking app is blocked">

An approved AI can use every app, calls and settings included, **except the ones on your block list.** On a new install the list already holds the payment, bank and securities apps SecondPhone knows. Check it and add your own:

SecondPhone → Home → **Protection & activity** → **Protected apps** → **Change**.

A blocked app is not opened, read, captured or touched, and its notifications stay hidden from the AI.

To stop the AI, tap **Pause** on Home. To cut it off for good, use **Revoke**. All the switches: [Stay in control](docs/control.md).

## Stuck?

This checks everything. The one thing it can change: on a phone set up before 0.4.12, it lets SecondPhone [turn its own accessibility back on](docs/security.md#turning-accessibility-back-on).

```sh
npx -y github:sweetheart-dev/secondphone#v0.6.1 doctor
```

| What you see | Do this |
|---|---|
| The phone charges but is not found | Use a data cable straight into the computer and pick **File transfer** in the phone's USB notification |
| "unauthorized" | Unplug, plug in again and tap **Allow** |
| `secondphone` is not in `/mcp` | Open a new Claude Code session |
| The approval ran out (30 minutes) | Run the same command with `approve` instead of `doctor` |
| Claude Code is not installed | Name your AI with `--agent`, or add `--no-claude` |
| Paused | Tap **Resume** on the phone, or run `secondphone resume` with the cable in. An AI can call `phone_resume` only if you allowed it on the phone |
| The phone restarted | Unlock it once. On a spare phone only the AI uses, [no screen lock](docs/install.md#restarts-without-your-hands) saves you that |
| No cable | [Set up over Wi-Fi](docs/install.md#advanced-wi-fi-instead-of-a-cable) |

Still stuck? Ask in [Discussions](https://github.com/sweetheart-dev/secondphone/discussions).

## How it works

<img src="docs/images/how-it-works.en.webp" width="100%" alt="AI, relay and phone: locked envelopes pass through the relay, and only the phone holds the key">

- **The phone calls out first.** No router settings, no port forwarding, no VPN.
- **The relay only passes locked envelopes.** It routes by the phone's name, `<phone-id>.sp.log8.kr`, and never decrypts.
- **Only the phone has the key.** It gets its own HTTPS certificate, and the private key never leaves it.

The public relay is free. You can also [run your own](docs/relay.md). The full model and its limits: [docs/security.md](docs/security.md).

### What setup does

It installs the signed app, turns on its permissions, registers your AI and arms the approval. `setup --dry-run` shows the plan without changing anything. Every change and how to undo it: [docs/install.md](docs/install.md#what-setup-does).

## Which phone?

Any arm64 Android 8.0+ phone you own or may use. **A spare phone is best:** the fewer accounts and the less personal data on it, the less an AI can see or do. Your everyday phone works too; read the next section first.

## Know the risks

- **An approved AI acts as you.** In every app you have not blocked, it can read the screen, tap, type, call, change settings and send messages from your accounts. A read-only approval lets it look but not act.
- **An AI with control can transfer files.** **Pause** cancels [file transfers](docs/security.md#files).
- **An AI can change protections and approve other AIs on SecondPhone’s screen.** This is on for new installs starting with 0.6.0. Updates preserve your setting, including the default off in 0.5.0. Turn off [AIs use SecondPhone's screen](docs/control.md#ais-on-secondphones-own-screen) under **Protection & activity**. To prevent new approvals by an AI, turn off **AIs connect other AIs** too.
- **Passwords and the clipboard are included.** It can type into password fields and read sensitive clipboard contents, such as a copied password. Those values go only to that AI and are never written to Recent activity or the logs.
- **A connected AI can let other AIs in.** On a new install, an AI you approved with control can approve and revoke other AIs without asking you; the phone shows a notice each time. An AI let in this way can use the phone but let in no one else, and revoking the one that let it in ends both. Turn it off: Home → **Protection & activity** → **AIs connect other AIs**. A phone that updated from a version before 0.4.12 keeps it off until you turn it on ([details](docs/security.md#approval-by-a-connected-ai)).
- **Setup gives SecondPhone a strong Android permission.** Android calls it `WRITE_SECURE_SETTINGS`; an app holding it could change many protected settings. SecondPhone uses it for one thing: turning its own accessibility service back on when Android turned it off, so nobody has to touch the phone. If you turn it off, it stays off. No AI can use the permission for another setting ([details and how to take it back](docs/security.md#turning-accessibility-back-on)).
- **Text can mislead it.** A message or web page on the screen can try to give the AI instructions.
- **App terms are yours to follow.** Some apps restrict automated use, and what the AI does counts as you.
- **Scripts and built-in recipes run without asking.** `kakao_share_send` sends a KakaoTalk message from your account. Switch any of them off under Settings → **Scripts**.
- **Other automation tools can clash.** While mobile-mcp or `uiautomator` holds UiAutomation, SecondPhone cannot see the screen. `doctor` shows which one it is.
- **The relay operator sees metadata.** They see IP addresses, the phone's hostname, and the time and size of traffic. The published relay code passes the content on without looking, but the operator, or someone who has broken into the server or its DNS, could get a new certificate for the phone's name and read and control the connection from the middle ([details](docs/security.md#what-the-relay-can-and-cannot-do)). If you do not want to trust an operator, [use your own relay and domain](docs/relay.md).

What always stays: your block list, Pause, the phone's PIN, your approval of the first AI (and of each new one, if you turn off **AIs connect other AIs**), and the signature check on updates.

## Roadmap

<img src="docs/images/roadmap.en.webp" width="100%" alt="Roadmap in three columns: Now, Next, Later. The list below has the same items">

- **Now:** one-command USB setup · approve a new AI with a tap on the phone · several phones through one hub
- **Next:** emergency stop with a volume key · faster screen reading · more app recipes
- **Later:** optional Shizuku mode · 32-bit ARM phones · setup tested on Windows

## More

| Page | What is in it |
|---|---|
| [Install in detail](docs/install.md) | Options, Wi-Fi, no computer, checking the download, updates |
| [Stay in control](docs/control.md) | Pause, revoke, blocked apps, activity |
| [Several phones](docs/several-phones.md) | Hub, names, main phones |
| [Recipes](recipes/README.md) | One-call tasks for apps |
| [Speed](docs/speed.md) | Measurements and their conditions |
| [Uninstall](docs/uninstall.md) | Remove the app, permissions and connectors |
| [Contributing](CONTRIBUTING.md) | Repository layout and tests |

Found a security problem? Open a [private advisory](https://github.com/sweetheart-dev/secondphone/security/advisories/new), not an issue.

## Credits

SecondPhone started from [DroidPod](https://github.com/HyunSeob/droidpod) by HyunSeob (MIT): its accessibility bridge, MCP tools and OAuth flow are the foundation of this app. SecondPhone added the relay, certificates that live on the phone, and the one-command setup.

[MIT License](LICENSE)
