# Connect an AI

Every AI connects to the same MCP URL and is approved once on the phone. `secondphone connect --agent <name>` does the CLI ones for you and prints the steps for the apps.

| AI | Guide | How |
| --- | --- | --- |
| Claude Code | [claude.md](claude.md) | CLI: registered for you |
| Codex CLI | [codex.md](codex.md) | CLI: registered for you |
| Antigravity CLI (agy) | [agy.md](agy.md) | CLI: registered for you |
| Meta Muse | [muse.md](muse.md) | App: you add a connector |
| Pickle | [pickle.md](pickle.md) | App: you add a connector |
| ChatGPT (Dot) | [chatgpt.md](chatgpt.md) | App: you add a connector |
| Gemini | [gemini.md](gemini.md) | App: you add a connector |
| Claude Duet | [duet.md](duet.md) | App: you add a connector |

Screenshots are not taken yet: each `<!-- capture: name -->` marks a place, and [captures.md](captures.md) lists them.

## The address, the code and approval

The Home tab shows your phone's **MCP URL**: `https://<phone-id>.sp.log8.kr/mcp`.

| Assistant | How |
|---|---|
| **Claude Code** | `setup` registers it. To do it by hand: `secondphone connect --agent claude --url <MCP URL>`. Then type `/reload-plugins` in the open Claude Code session (a server added while a session is open does not show in it until then) and run `/mcp` → **secondphone** → **Authenticate**. If it is still not listed, open a new session. Check the entry with `claude mcp get secondphone`. A second phone gets its own name, such as `secondphone-2`; the command prints it |
| **Codex**, **agy** | `--agent codex` or `--agent agy` registers it. Codex: `codex mcp login secondphone`, then a new session. agy: a new session |
| **An assistant with custom connectors** (Meta Muse and others) | Add a remote MCP connector with the MCP URL and approve it on the consent page. The connector belongs to your account, so you can then chat from any device, for example Muse on the web at muse.ai, and the phone does the work |
| **A chat agent** (Pickle and others) | On the Home tab tap **Copy setup prompt** and paste it into the chat. `setup` prints the same kind of prompt. The agent connects and shows you a link to approve |

Every new connection opens a consent page in a browser, and that page asks for a **pairing code**. To get one, tap **Connect a new AI** on the phone's Home tab. The code is shown for 10 minutes and works only during that time; outside it, nobody can pair, even with the address. Instead of the code you can press **Approve on the phone instead** and tap, on the phone, the number the page shows.

**Over USB, approval is automatic too.** `setup --usb` arms approval over the cable for 30 minutes, for this computer's browser: a short page opens in it. Press **Approve on the phone instead** on the consent page in the same browser and the command approves that one request over adb, with no code and no tap on the phone. Keep the cable in until then; `secondphone approve` arms it again. Only the adb shell can do this, never a remote AI ([security model](../security.md#approval-over-usb)).

- If the code expired or the app was restarted, tap **Connect a new AI** again for a new one.
- After 10 wrong codes pairing locks until you unlock it on the phone.
- Assistants that are already connected stay connected through all of this.
