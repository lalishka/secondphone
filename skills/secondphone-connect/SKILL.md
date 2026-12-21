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
   - The entry name is `secondphone`. If that name already holds another phone, it is never overwritten: the command asks for a name, or uses `secondphone-2` (then `-3`, …) when no one is at the terminal, and prints the name it used (`name` in `--json`). Use that name below. A taken `--name` stops with an error.
   - `claude`: `claude mcp add --transport http <name> <url> -s user`. Then the user opens a **new** Claude Code session (a server added while a session is open does not show in its `/mcp`) and runs `/mcp` → **<name>** → **Authenticate**. Check: `claude mcp get <name>`.
   - `codex`: `codex mcp add <name> --url <url>`, then `codex mcp login <name>`, then a new Codex session. Check: `codex mcp get <name>`.
   - `agy`: `agy mcp add --type http <name> <url>` (saved in `~/.gemini/config/mcp_config.json`), then a new agy session. Check: `agy mcp list`.
   - `muse`, `pickle`, `chatgpt`, `duet`: the command prints the screens to tap. Read them to the user one at a time. Only the user can add a connector in those apps.
4. The consent page asks for a code. The user taps **Connect a new AI** on the phone's Home tab and types the code. Never read, print or store the code.
5. Verify: ask the AI to call `phone_status`. `connect` already checks that the phone answers 401 with OAuth metadata; a message about not reaching the phone means it is offline, not that the entry failed.

## Claude Code from anywhere (recommended)

The phone is reached through the relay, so Claude Code works from any network once registered and signed in. Tokens refresh by themselves (access 30 days, refresh 90 days from last use), so sign-in happens once. With the owner's Mac agent pinned on the phone and an allow rule for Claude Code, connect with the owner link URL (`https://<phone>/k/<key>/mcp`) and no code is needed (docs/design/owner-auto-approval.md). The key in that URL is a secret: never print it.

## When it goes wrong

- "already has another secondphone address": `--name` named an entry that holds a different phone. Leave `--name` out to get a free name, or pick another. To replace it, remove the old entry (`claude mcp remove <name> -s user`, `codex mcp remove <name>`, `agy mcp remove <name>`) only after the user says so, then connect again.
- `/mcp` does not list the phone: the session was open before the server was added. Open a new session.
- `claude mcp list` shows "Needs authentication": step 3's sign-in has not happened yet.
- Request `phone:read` first and `phone:control` only when the user wants the phone operated.

Guides per AI: docs/agents/<name>.md.
