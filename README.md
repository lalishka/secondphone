<div align="center">

<img src="docs/brand/secondphone-logo-rounded.png" width="140" alt="SecondPhone logo: a smiling phone whose face spells 2nd">

# SecondPhone

**Give your AI a second phone.**
Turn a spare Android phone into a phone your AI assistant can see and use: open apps, read the screen, tap, type, and reply to notifications.

No root. No PC left running. No Tailscale account.

[한국어 안내](README.ko.md) · [How it works](#how-it-works) · [Install](#install) · [Connect your AI](#connect-your-ai) · [Stay in control](#stay-in-control) · [Security](#security)

</div>

---

## What it does

Install one app on a spare Android phone. SecondPhone gives that phone its own HTTPS address that speaks [MCP](https://modelcontextprotocol.io), so an assistant that supports remote MCP servers with OAuth can use it:

- **Claude Code** (the setup command registers the phone for you)
- chat agents such as **Meta Muse** or **Pickle**, through a connector or a pasted setup prompt
- any other client that connects to a remote MCP server

Ask your assistant things like:

> "Open KakaoTalk and send 'running 10 minutes late' to my self-chat."
> "What notifications did I miss? Reply 'thanks' to the last one."
> "Open the Calculator and compute 321 × 654."

The phone runs on Wi-Fi or mobile data by itself. Your laptop can be off.

## How it works

![How SecondPhone keeps your phone private](docs/images/how-it-works.png)

1. **The phone dials out first.** It opens a connection to a small relay server. No router settings, no port forwarding, no VPN account.
2. **Your AI sends a sealed request.** It goes to the phone's own address, `https://<phone-id>.sp.log8.kr`.
3. **Only the phone can open it.** The phone gets its own HTTPS certificate (Let's Encrypt, with ZeroSSL as a fallback). The private key never leaves the phone, so the relay passes along locked boxes it cannot read.

The relay routes by the name on the envelope (TLS SNI) and never decrypts phone traffic. You can run your own relay with one binary. See [Self-host the relay](#self-host-the-relay).

## Install

You need an **arm64 Android phone running Android 9 or newer** that you don't use for anything else. A factory-reset spare is ideal.

### Option A: USB, one command (recommended)

On a Mac or Linux computer you need [Node.js](https://nodejs.org) 20 or newer. Plug the phone in with USB debugging on, then run:

```sh
npx github:sweetheart-dev/secondphone#v0.2.0 setup
```

That one command:

- finds `adb`, or downloads it if your computer has none (see [About adb](#about-adb))
- downloads the latest release APK, checks it against the release's `SHA256SUMS.txt` and checks that it is signed with the SecondPhone release certificate, then installs it (an up-to-date install is kept as it is)
- turns on every permission over USB: notifications, restricted settings, accessibility, notification access and the battery exemption, so you don't tap through Android settings
- checks that accessibility is really bound, not just switched on
- opens the app if needed, waits until the phone is live on the relay, and prints its MCP address
- registers the phone with Claude Code in user scope as `secondphone`
- prints a setup prompt you can paste into a chat agent

When it finishes, unplug the phone. Setup needed the cable only to install the app and switch on its permissions; from then on your AI reaches the phone through the relay, so the phone just has to stay powered and connected to the internet. Run `npx github:sweetheart-dev/secondphone#v0.2.0 doctor` at any time to see what is working. It only reads; it changes nothing.

> **Turn on USB debugging:** open Settings → About phone → Software information and tap **Build number** 7 times. Then go to Settings → Developer options and turn on **USB debugging**. When the phone asks, tap **Allow**.

Options:

| Option | Command | What it does |
|---|---|---|
| `--wifi` | `setup` | Pairs over Wi-Fi with a QR code instead of a USB cable. See Option B |
| `--dry-run` | `setup` | Lists what setup would do. Changes nothing on the phone or the computer: no download, no QR code, no pairing |
| `--no-claude` | `setup` | Skips Claude Code registration. **Use it if Claude Code is not installed**, otherwise setup stops with an error at that last step |
| `--apk FILE` | `setup` | Installs a local APK instead of downloading. A `SHA256SUMS.txt` next to it is checked if present. The file must be signed with the SecondPhone release certificate; an APK you built and signed yourself is refused, so install that one with `adb install` |
| `--fix` | `setup` | Stops a known automation helper (mobile-mcp, `uiautomator`) that keeps accessibility from binding |
| `--fast` | `setup` | Sets the three Android animation scales to 0 |
| `--serial SERIAL` | both | Picks a phone when several are connected. With `--wifi`, give the phone's hardware serial: setup then accepts the QR scan from that phone only |
| `--url URL` | both | Supplies the MCP address when it can no longer be read from the phone's log |
| `--json` | both | Prints machine-readable output |

### Option B: Wi-Fi, scan a QR code (no cable)

This needs **Android 11 or newer**, and the phone and the computer on the same Wi-Fi network.

1. On the phone, open Settings → Developer options and turn on **Wireless debugging**. (Developer options appear after you tap **Build number** 7 times, as in the note above.)
2. On the computer, run:

   ```sh
   npx github:sweetheart-dev/secondphone#v0.2.0 setup --wifi
   ```

3. A QR code appears in the terminal. On the phone, tap **Wireless debugging** → **Pair device with QR code** and scan it.

Setup then continues exactly as in Option A, over Wi-Fi. Every other option works with `--wifi`.

- The QR code holds a one-time random name and password. They are made fresh on each run and are never printed as text.
- Setup pairs only with the phone that scanned this QR code, and connects only to that phone. Other phones on the network and devices already connected to `adb` are left alone. Pairing adds this computer to the phone's paired devices; to undo it, choose **Forget** under Wireless debugging.
- Setup does not turn on Developer options, Wireless debugging or Wi-Fi for you. Those stay your choice.
- When setup has finished you can turn **Wireless debugging** off again. It was needed only for setup; the phone is reached through the relay and has to stay powered and connected to the internet.
- If no phone is found within two minutes, check that both devices are on the same network. Guest and office networks often block device discovery (mDNS); use USB there.

### About adb

`adb` is Google's tool for talking to an Android phone from a computer. If `adb` is already on your `PATH`, setup uses it and changes nothing.

If it is not, `setup` downloads the official [Android Platform-Tools](https://developer.android.com/tools/releases/platform-tools) for macOS or Linux (x86_64) from `dl.google.com` and unpacks it into `~/.secondphone/platform-tools/`. Before unpacking, it checks the file against the size and SHA-1 digest in Google's own SDK repository list. SHA-1 is the only digest Google publishes for this file, so that is what is checked; the download itself uses HTTPS. Your `PATH` is not changed, nothing else is installed, and Homebrew is not needed. Later runs reuse the checked copy. To remove it, delete `~/.secondphone`.

`doctor` shows which `adb` is in use. It never downloads; if there is no `adb` at all, it tells you to run `setup`.

### Option C: No computer

1. On the phone, download `secondphone-v0.1.0.apk` from [Releases](https://github.com/sweetheart-dev/secondphone/releases/latest) and install it. Android asks you to allow your browser to install apps.
2. Open SecondPhone. The **Finish setup** screen lists five items: **Notifications**, **Accessibility service**, **Notification access**, **Battery optimization** and **Relay connection**. Tap the button on each of the first four and switch the setting on. The relay connects by itself.
3. On Android 13 or newer, Android blocks accessibility and notification access for apps installed from a file. Tap **Open App Info**, then the **⋮** menu at the top right, then **Allow restricted settings**, and go back to step 2.
4. Wait for the Home tab to show **Live · Relay**. The first certificate can take a minute. The **MCP URL** and the **Connect a new AI** button appear below it.

Android does not let any app grant itself these permissions, so without a computer they must be turned on once by hand.

## Connect your AI

The Home tab shows your phone's **MCP URL**: `https://<phone-id>.sp.log8.kr/mcp`.

| Assistant | How |
|---|---|
| **Claude Code** | `setup` registers it. To do it by hand: `claude mcp add --transport http secondphone <MCP URL> -s user`. Then, in Claude Code, `/mcp` → **secondphone** → **Authenticate** |
| **An assistant with custom connectors** (Meta Muse and others) | Add a remote MCP connector with the MCP URL and approve it on the consent page |
| **A chat agent** (Pickle and others) | On the Home tab tap **Copy setup prompt** and paste it into the chat. `setup` prints the same kind of prompt. The agent connects and shows you a link to approve |

Every new connection opens a consent page in a browser, and that page asks for a **pairing code**. To get one, tap **Connect a new AI** on the phone's Home tab. The code is shown for 10 minutes and works only during that time; outside it, nobody can pair, even with the address.

- If the code expired or the app was restarted, tap **Connect a new AI** again for a new one.
- After 10 wrong codes pairing locks until you unlock it on the phone.
- Assistants that are already connected stay connected through all of this.
- When a script approval or an owner sign-in page asks for a code, use the same button.

## Stay in control

Everything here is on the phone, in the SecondPhone app.

| You want to | Where |
|---|---|
| Stop all remote access now | Home → **Pause**. The banner turns to **Paused** until you tap **Resume** |
| Disconnect one assistant | Home → **Access & Protection** → **Connected clients** → **Revoke** next to it |
| Disconnect everything | Home → **Access & Protection** → **Connected clients** → **Revoke All** |
| Keep the AI out of an app | Home → **Access & Protection** → switch on **Protect sensitive apps**, then **Protected apps** → **Change** and pick the apps |
| See what an assistant did | Home → **Access & Protection** → **Recent activity** → **View** |
| Show when an assistant is in control | Home → **Access & Protection** → **Control indicator** |
| Decide what scripts may do | Settings → **Scripts** → **Policy** → **Change** |
| Use another relay | Settings → **Network** → **Relay address (host:port)** → **Save & Restart** |
| Update the app | Settings → **Updates** |

Protected apps are only the ones you select; nothing is protected until you pick it. A protected app is not opened, read, captured or touched, and its notifications are neither listed nor answered.

While paused, `setup` stops and asks you to resume first, and `doctor` reports **Paused**.

Don't uninstall SecondPhone or clear its data unless you mean to start over. The phone's address comes from a key kept in the app's storage, so that gives the phone a new address and every assistant has to be connected again.

## Speed

These numbers are an earlier baseline measured with DroidPod, the app SecondPhone is built on, before the relay transport. They are **not a SecondPhone benchmark**. The task was sending a KakaoTalk message to a self-chat on a Galaxy S24+:

| Assistant | Time | Why |
|---|---|---|
| Meta Muse | **27.7 s** | sent one script with 18 steps |
| Pickle | **121.3 s** | 13 separate tool calls |

Most of the time went to the AI thinking between steps, not the phone. The same MCP tools are in SecondPhone, so batching steps into one `phone_script` call should matter just as much, but SecondPhone has not been benchmarked the same way yet.

### What was checked on SecondPhone v0.1.0

One run on one Galaxy S24+, through the public relay, with Meta Muse. Times include the one-time approval steps, so they are not comparable with the table above.

| Step | Time |
|---|---|
| `phone_status` after connecting | 48.6 s |
| Calculator, 321 × 654 (the phone showed 209,934) | 75.2 s |

## Security

SecondPhone gives an AI full control of a phone. Treat it like that.

- **Use a dedicated phone.** Sign in only to accounts you are willing to let an AI use.
- **End-to-end TLS.** TLS ends on the phone. The relay forwards encrypted bytes and does not hold the certificate key.
- **Pairing on the phone.** New clients need a code that the phone shows for 10 minutes after you tap **Connect a new AI**, and can be approved as read-only or with control.
- **Pause, revoke, protect.** See [Stay in control](#stay-in-control).
- **Platform rules.** Automating apps like Instagram or KakaoTalk may break their terms. Go slow and act like a person.

[docs/security.md](docs/security.md) describes the model and its limits, including what the relay operator can and cannot do. To report a vulnerability, open a [private security advisory](https://github.com/sweetheart-dev/secondphone/security/advisories/new) instead of a public issue.

## Self-host the relay

The public relay at `relay.sp.log8.kr` is free to use. To run your own, with Go installed:

```sh
cd relay
GOOS=linux GOARCH=amd64 go build -o secondphone-relay ./cmd/secondphone-relay
./secondphone-relay -domain sp.example.com -listen :443
```

Point `sp.example.com`, `relay.sp.example.com` and `*.sp.example.com` at the server as **DNS only**. A CDN proxy would end TLS in front of the phone, so don't use one. In the app, enter `relay.sp.example.com:443` under Settings → **Network** → **Relay address (host:port)** and tap **Save & Restart**. The phone's address changes to the new domain, so connect your assistants again. `relay/cmd/fakephone` checks a deployment end to end from any computer.

Limits and abuse handling (defaults are in brackets):

| Flag | What it does |
|---|---|
| `-max-conns` [4096], `-max-conns-per-ip` [64] | Concurrent TCP connections, total and per client IP |
| `-max-streams` [64], `-max-streams-per-ip` [8] | Concurrent connections to one phone, total and from one IP |
| `-max-phones` [2000] | Phones online at once |
| `-registrations-per-ip-hour` [10] | New device keys accepted from one IP per hour |
| `-idle` [2m] | Close a forwarded connection after this long with no bytes |
| `-deny-file` | Blocked device IDs, one per line. Reloaded on `SIGHUP` and every 30 s; denied phones are cut off at once |
| `-abuse-email`, `-security-email` | Contacts on the page at `https://sp.example.com` and in its `/.well-known/security.txt` |

## Repository layout

| Path | What |
|---|---|
| `app/` | Android app and the Go server that runs on the phone |
| `relay/` | Pass-through relay server, plus the phone-side tunnel and certificate client |
| `bin/`, `lib/` | `secondphone` setup CLI |
| `docs/` | Security model, network design and images |
| `SKILL.md` | Optional skill that teaches an agent to set up and use SecondPhone |

Documents under `app/` come from DroidPod and still describe its Tailscale transport in places. Where they differ from this README, this README and `docs/` describe SecondPhone.

## Roadmap

- One-shot recipes for popular apps. The first ones are in [`recipes/`](recipes/README.md): `kakao_send` and `kakao_read` in `recipes/kakaotalk/`, `notification_summary` in `recipes/system/`. They were checked on one phone (Galaxy S24+, Android 17, KakaoTalk 26.11.0 with the Korean interface); timings are in [`docs/benchmarks.md`](docs/benchmarks.md). `secondphone recipes install` lists them and how to save one; it installs nothing. Opening a link in an app is still planned. Saved scripts (`phone_scripts`, `phone_run_script`) work today
- Volume-key emergency stop
- Approve new connections with a button on the phone (no code to type)
- Faster screen reading and an optional Shizuku mode
- 32-bit ARM phones and a Windows-tested setup command

## Credits

SecondPhone started from [DroidPod](https://github.com/HyunSeob/droidpod) by HyunSeob (MIT). Its accessibility bridge, MCP tools and OAuth flow are the foundation of this app. We replaced the Tailscale transport with a pass-through relay and phone-owned certificates, and added the one-command setup.

## License

[MIT](LICENSE)
