# AGENTS.md: setting up SecondPhone for a user

You are an AI assistant (Claude Code, Codex, agy or another). The user gave you this repository and wants to use it ("I want to do this", "set this up", "이거 하고 싶어"). SecondPhone lets an AI see and use an Android phone over MCP. Your job: get the app onto their phone and connect an AI, with as little for them to do as possible.

Developers changing this repository: read [CONTRIBUTING.md](CONTRIBUTING.md) and [app/AGENTS.md](app/AGENTS.md) instead.

## 1. Ask one question, nothing else

Ask it as multiple choice, in the same message as the picture (section 2). In Claude Code, use the AskUserQuestion tool; in other tools, a short numbered list. Do not ask anything else first: no phone model, no Android version, no relay, and no way to connect. The phone connects with a USB cable (section 3).

**Which AI should use the phone?**

| Choice | `--agent` |
|---|---|
| This AI, the one you are talking to (Recommended) | `claude` for Claude Code, `codex` for Codex, `agy` for Antigravity |
| Meta Muse | `muse` |
| Pickle | `pickle` |
| ChatGPT | `chatgpt` |
| Claude app (Duet) | `duet` |

Every choice installs the same way, over the cable. For Muse, Pickle, ChatGPT and Duet the command prints the MCP URL; add `--verbose` for the steps to add it as a connector in that app.

## 2. Show the picture, with the question

Show the picture of the three steps, plug in, run, approve (open it, or give the link): [docs/images/steps.en.webp](docs/images/steps.en.webp) (https://github.com/sweetheart-dev/secondphone/blob/main/docs/images/steps.en.webp), or for a Korean speaker [docs/images/steps.ko.webp](docs/images/steps.ko.webp) (https://github.com/sweetheart-dev/secondphone/blob/main/docs/images/steps.ko.webp).

## 3. Plug the phone in, then run one command

Use an arm64 phone running Android 8.0 or newer. Android 8 requires SecondPhone 0.5.0 or later. Remote screen locking needs Android 9 or newer. On Android 8 through 10, ask the owner to tap **Enable screenshots** on Home again after a pause or app restart.

Explain this before connecting an AI. New installs from 0.6.0 let an AI with control operate SecondPhone itself, including removing app protections and approving other AIs. Updates keep the existing setting. Turn off **AIs use SecondPhone's screen** under **Protection & activity** to block this. To prevent an AI from approving another one, turn off **AIs connect other AIs** too.

The phone is set up over a USB cable. Installing the app from the phone's browser instead is blocked on most phones with Google Play: Google Play Protect stops an app that asks for accessibility when it was downloaded in a browser ("App blocked to protect your device", with only OK; seen on a Galaxy on 2026-12-21; [Google's guidance](https://developers.google.com/android/play-protect/warning-dev-guidance)). Play Protect can also warn about USB installs. Stop if it flags the app as harmful and keep protection enabled.

Walk the user through these, one at a time, and wait for each:

1. **Plug the phone into this computer** with a USB cable, and unlock it.
2. **Turn on Developer options.** Galaxy: Settings → About phone → Software information → tap **Build number** 7 times. Pixel and most others: Settings → About phone → tap **Build number** 7 times. The phone may ask for its PIN; it then says developer mode is on.
3. **Turn on USB debugging.** Galaxy: Settings → **Developer options** (now at the bottom of Settings) → **USB debugging**. Pixel: Settings → System → **Developer options** → **USB debugging**. Confirm with OK.
4. **Allow this computer.** A box **Allow USB debugging?** appears on the phone. Tick **Always allow from this computer** and tap **Allow**. If no box appears, unplug the cable and plug it in again.

Then run (needs Node.js 20 or newer; do not clone this repository, and never pipe a script into a shell):

```sh
npx -y github:sweetheart-dev/secondphone#v0.6.1 setup --usb --agent <agent>
```

- **No phone found** although the phone charges: the cable may charge only. Ask for the cable that came with the phone or another data cable, plugged straight into the computer (not a hub), and in the phone's USB notification pick **File transfer**. The command prints these steps too.
- **The phone says unauthorized**: the box in step 4 was missed. Unplug and plug in again; if no box comes, Developer options → **Revoke USB debugging authorizations**, then plug in again.
- The command prints what is ready, the next step, and where to go when stuck. While a connected AI may approve other AIs (on for a new install) it says so in one more line: tell the user that too. Relay the next step, one at a time. `--verbose` prints every step, the prompts and the saved scripts.

**No cable at all.** Only then, offer Wi-Fi: `setup --wifi --agent <agent>` (Android 11 or newer, phone and computer on the same Wi-Fi; Developer options → **Wireless debugging** → **Pair device with QR code**). It also installs with adb, but whether Play Protect lets that install through has not been checked on a phone yet (확인 필요): if the phone shows the same block, a cable is the way.

`setup --phone-only` (a QR code that downloads the APK in the phone's browser) is still there for phones without Google Play Protect, but it is advanced and not recommended: do not offer it first.

## 4. Finish the connection yourself when the AI is you

Every AI is approved once.

- **Approval over the cable is automatic.** `setup --usb` arms approval over the cable for 30 minutes. A short page opens in this computer's browser; on the consent page, in the same browser, the user presses **Approve on the phone instead**, and the command approves that one request over adb: no code and no tap on the phone. Keep the cable in until the AI is approved. If the 30 minutes run out, run `npx -y github:sweetheart-dev/secondphone#v0.6.1 approve` and press the button again. If the command says approval over USB is not available, or the page keeps waiting, fall back to the next item.
- **Wi-Fi, or as a fallback**: the consent page offers two ways: type the 6-digit code from **Connect a new AI** on the phone, or press **Approve on the phone instead** and tap the number the page shows. Tell the user to tap **Connect a new AI** on the phone's Home tab first.

The entry name is `secondphone`. For a second phone, see Rules: it goes behind the hub and needs no entry of its own. With `--no-hub` it gets `secondphone-<name>` (`--name sp2`), or `secondphone-2` when no name is given, and the command prints the name it used: use that name below. It never overwrites an entry.

- **Claude Code**: `setup --usb --agent claude` registers the phone as an MCP server. **A server added while a Claude Code session is open does not show in that session until it is reloaded.** Do not send the user to a new session. Tell the user: "Type `/reload-plugins` here, then run `/mcp`, choose `<name>`, then Authenticate." `/reload-plugins` is a command only the user can type. The [Claude Code docs](https://code.claude.com/docs/en/commands) describe it for plugins; that it also loads a server added with `claude mcp add` is not documented (확인 필요). Only if `<name>` still does not show in `/mcp`, have them open a new session. If you already have the `mcp__<name>__authenticate` tool, call it and give the user the URL it returns instead. Check the entry with `claude mcp get <name>`.
- **Codex**: run `codex mcp login <name>`; it opens the consent page. Then open a new Codex session. Check with `codex mcp get <name>`.
- **agy**: start a new agy session and ask it to call `phone_status`. Check with `agy mcp list`.
- **Muse, Pickle, ChatGPT, Duet**: relay the connector steps one at a time (`connect --agent <agent> --verbose` prints them), with the MCP URL the command printed (also on the phone's Home tab).

Done when a call to `phone_status` answers. Then suggest a first task, such as "open the Calculator and compute 321 × 654".

## Rules

- **Several phones: the first phone is the hub.** The hub is an always-on spare phone, never the owner's main phone. Connect the AI to the hub only. Plug in the next phone and the hub together and run `setup --usb` for the new phone: it asks to tie the phone to the hub (yes by default) and names it `sp2`, `sp3`, … or `--name <name>` (lowercase letters, digits, -). `hub add --serial <phone> --hub-serial <hub> --name <name>` does the same by hand. Then pass `device: "<name>"` to reach it (`phone_list` shows the names). Without `device` a call stays on the hub. A phone with **Hub calls: 1 hour after opening** on refuses hub calls (`hub_window_closed`) except for an hour after its owner taps SecondPhone on it: ask the owner to open it and tap its screen, do not retry.
- For multiple phones, use example labels `sp1`, `sp2` (second phones) and `mp1`, `mp2` (main phones). Confirm the selected device before issuing a command. Use the owner’s permission for each main-phone test.

- Use only a phone the user owns or may use; a spare phone is best. Point them to [Know the risks](README.md#know-the-risks) once.
- Never type, read back or store the pairing code or tokens yourself. The user approves on the phone.
- Do not turn off Android protections beyond what the steps name, and do not install anything else on the phone.
- Stuck: `npx -y github:sweetheart-dev/secondphone#v0.6.1 doctor` (USB) and the skills in [skills/](skills/): `secondphone-setup`, `secondphone-connect`, `secondphone-uninstall`, `secondphone-relay`. Every command: `secondphone -h`.
