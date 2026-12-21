# AGENTS.md: setting up SecondPhone for a user

You are an AI assistant (Claude Code, Codex, agy or another). The user gave you this repository and wants to use it ("I want to do this", "set this up", "이거 하고 싶어"). SecondPhone lets an AI see and use an Android phone over MCP. Your job: get the app onto their phone and connect an AI, with as little for them to do as possible.

Developers changing this repository: read [CONTRIBUTING.md](CONTRIBUTING.md) and [app/AGENTS.md](app/AGENTS.md) instead.

## 1. Ask two questions, nothing else

Ask both at once, as multiple choice, in the same message as the picture (section 2). In Claude Code, use the AskUserQuestion tool; in other tools, a short numbered list. Do not ask anything else first: no phone model, no Android version, no relay.

**Q1. How will the phone connect?**

| Choice | Means |
|---|---|
| USB cable | The phone is plugged into this computer with USB debugging on. The most automatic way. |
| Phone only (Recommended when unsure) | No cable, no developer options. The user scans a QR code and taps through the app. |

**Q2. Which AI should use the phone?**

| Choice | `--agent` |
|---|---|
| This AI, the one you are talking to (Recommended) | `claude` for Claude Code, `codex` for Codex, `agy` for Antigravity |
| Meta Muse | `muse` |
| Pickle | `pickle` |
| ChatGPT | `chatgpt` |
| Claude app (Duet) | `duet` |

## 2. Show the picture, with the questions

Show [docs/images/setup-flow.jpg](docs/images/setup-flow.jpg) (https://github.com/sweetheart-dev/secondphone/blob/main/docs/images/setup-flow.jpg) (open it, or give the link) so the user sees the whole path: phone, connection, relay, AI, one approval, then the AI uses the phone.

## 3. Run one command

Needs Node.js 20 or newer. Do not clone this repository, and never pipe a script into a shell.

```sh
# Q1 = USB cable
npx -y github:sweetheart-dev/secondphone#v0.3.2 setup --usb --agent <agent>

# Q1 = Phone only
npx -y github:sweetheart-dev/secondphone#v0.3.2 setup --phone-only --agent <agent>
```

- **Phone only** prints a large QR code and also opens it in the browser as a page (`~/.secondphone/install-qr.html`). Tell the user: **"Scan the QR code on your screen with your phone camera."** Scanning downloads the app straight from GitHub Releases. Your tool output may be folded away from the user, so point them to the browser page, or give them the file path.
- Then relay every numbered step the command printed, in order, without dropping any. Keep the Samsung **Auto Blocker** step: on a Galaxy phone it silently blocks the install. The app's **Finish setup** screen walks the user through the rest (Samsung Auto Blocker, Allow restricted settings, four switches). What only a person can do: allow the browser to install apps, and the taps inside Android settings.
- **USB cable**: if the command says no phone is found, tell the user to switch on USB debugging (Settings, About phone, tap Build number 7 times, then Developer options, USB debugging) and tap **Allow** on the phone. Then run it again.

## 4. Finish the connection yourself when the AI is you

Every AI is approved on the phone once.

- **USB cable: approval is automatic.** `setup --usb` arms approval over the cable for 10 minutes. On the consent page the user presses **Approve on the phone instead**, and the command approves that one request over adb: no code and no tap on the phone. Keep the cable in until the AI is approved. If the 10 minutes run out, run `npx -y github:sweetheart-dev/secondphone#v0.3.2 approve` and press the button again. If the command says approval over USB is not available, or the page keeps waiting, fall back to the next item.
- **Phone only, Wi-Fi, or as a fallback**: the consent page offers two ways: type the 6-digit code from **Connect a new AI** on the phone, or press **Approve on the phone instead** and tap the number the page shows. Tell the user to tap **Connect a new AI** on the phone's Home tab first.

- **Claude Code**: `setup --usb --agent claude` registers the phone as the MCP server `secondphone`. With phone only, ask the user for the **MCP URL** on the phone's Home tab (they can type it or send a screenshot, which you read), then run `npx -y github:sweetheart-dev/secondphone#v0.3.2 connect --agent claude --url <URL>`. To sign in, call the `mcp__secondphone__authenticate` tool if you have it, and give the user the URL it returns. Otherwise ask the user to run `/mcp`, choose `secondphone`, then Authenticate. A server added during this session may need a restart of Claude Code before it shows up.
- **Codex**: after `connect --agent codex --url <URL>` (or USB setup), run `codex mcp login secondphone`; it opens the consent page.
- **agy**: after `connect --agent agy --url <URL>`, start agy and ask it to call `phone_status`.
- **Muse, Pickle, ChatGPT, Duet**: relay the connector steps the command printed, with the MCP URL from the Home tab.

Done when a call to `phone_status` answers. Then suggest a first task, such as "open the Calculator and compute 321 × 654".

## Rules

- For multiple phones, use example labels `sp1`, `sp2` (second phones) and `mp1`, `mp2` (main phones). Confirm the selected device before issuing a command. Use the owner’s permission for each main-phone test.

- Use only a phone the user owns or may use; a spare phone is best. Point them to [Know the risks](README.md#know-the-risks) once.
- Never type, read back or store the pairing code, tokens or the owner link yourself. The user approves on the phone.
- Do not turn off Android protections beyond what the steps name, and do not install anything else on the phone.
- Stuck: `npx -y github:sweetheart-dev/secondphone#v0.3.2 doctor` (USB) and the skills in [skills/](skills/): `secondphone-setup`, `secondphone-connect`, `secondphone-uninstall`, `secondphone-relay`. Every command: `secondphone -h`.
