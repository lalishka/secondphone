---
name: secondphone-connect
description: Use when the user wants to connect, add, re-register or switch an AI (Claude Code, Codex, agy, Meta Muse, Pickle, ChatGPT, Claude Duet) to their SecondPhone, wants Claude Code to control the phone from anywhere, or sees "another secondphone address", "Needs authentication", 401 or "No MCP URL found". Triggers include "Claude 에 폰 붙여줘", "Codex 에서 폰 쓰게", "커넥터 추가", "connect my phone to ChatGPT".
---

# Connect an AI to SecondPhone

One phone, many AIs: each AI gets its own connector to the same MCP URL and is approved once on the phone.

## Steps

1. Get the URL. In order: the user's `--url` (Home tab → MCP URL), the phone over adb, or the address saved by an earlier `setup`. `secondphone status` shows what is known.
2. Preview: `secondphone connect --agent <name> --dry-run`.
3. Run `secondphone connect --agent <name> [--url <MCP URL>]`. Names: `claude`, `codex`, `agy`, `muse`, `pickle`, `chatgpt`, `duet`; several with commas.
   - The entry name is `secondphone`. A second phone set up with `setup --usb` goes behind the hub and needs no entry. With `--no-hub --name sp2` it is `secondphone-sp2`. If a name already holds another phone, it is never overwritten: the command asks for a name, or uses `secondphone-2` (then `-3`, …) when no one is at the terminal, and prints the name it used (`name` in `--json`). Use that name below. A taken `--name` stops with an error.
   - `claude`: `claude mcp add --transport http <name> <url> -s user`. Then the user types `/reload-plugins` in the open Claude Code session (a server added while a session is open does not show in its `/mcp` until then) and runs `/mcp` → **<name>** → **Authenticate**. Only if it still does not show, a new session. Check: `claude mcp get <name>`.
   - `codex`: `codex mcp add <name> --url <url>`, then `codex mcp login <name>`, then a new Codex session. Check: `codex mcp get <name>`.
   - `agy`: `agy mcp add --type http <name> <url>` (saved in `~/.gemini/config/mcp_config.json`), then a new agy session. Check: `agy mcp list`.
   - `muse`, `pickle`, `chatgpt`, `duet`: the command prints the screens to tap. Read them to the user one at a time. Only the user can add a connector in those apps.
4. Approve. If **AIs connect other AIs** is on (0.4.12 or newer: on for a new install, off on a phone that updated until its owner turns it on, on Home or with `secondphone approve --by-ai on` over the cable), an AI that is already connected can do it with `phone_connections`: `open`, then the consent page's **Approve on the phone instead**, then `list` and `approve` with the number the page shows. Otherwise: With the phone on the cable, `secondphone approve` (started by `setup --usb`, 30 minutes) approves the request when the user presses **Approve on the phone instead** on the consent page. Otherwise the user taps **Connect a new AI** on the phone's Home tab and types the code, or taps the matching number. Never read, print or store the code.
5. Verify: ask the AI to call `phone_status`. `connect` already checks that the phone answers 401 with OAuth metadata; a message about not reaching the phone means it is offline, not that the entry failed.

## Claude Code from anywhere (recommended)

The phone is reached through the relay, so Claude Code works from any network once registered and signed in. Tokens refresh by themselves (access 30 days, refresh until revoked on the phone), so sign-in happens once.

## When it goes wrong

- "already has another secondphone address": `--name` named an entry that holds a different phone. Leave `--name` out to get a free name, or pick another. To replace it, remove the old entry (`claude mcp remove <name> -s user`, `codex mcp remove <name>`, `agy mcp remove <name>`) only after the user says so, then connect again.
- `/mcp` does not list the phone: the session was open before the server was added. Type `/reload-plugins`; if it still does not show, open a new session.
- `claude mcp list` shows "Needs authentication": step 3's sign-in has not happened yet.
- Request `phone:read` first and `phone:control` only when the user wants the phone operated.

Guides per AI: docs/agents/<name>.md.
