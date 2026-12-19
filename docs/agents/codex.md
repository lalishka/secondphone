# Codex CLI

[한국어](./codex.ko.md)

1. Register: `secondphone connect --agent codex`. It runs `codex mcp add secondphone --url <url>`, which writes `[mcp_servers.secondphone]` to `~/.codex/config.toml`.
2. Sign in: `codex mcp login secondphone`. On the phone's Home tab tap **Connect a new AI** and type the code it shows into the consent page. The code lasts 10 minutes; never paste it into a chat. _[screenshot: codex-login]_ <!-- capture: codex-login -->
3. Check: `codex mcp list` and ask Codex to call phone_status.

- Remove: `codex mcp remove secondphone`.
