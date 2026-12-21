# Claude Code

[한국어](./claude.ko.md)

Recommended: works from any network, signs in once, refreshes by itself.

1. Register: `secondphone connect --agent claude` (or with `--url <MCP URL>`). It runs `claude mcp add --transport http secondphone <url> -s user` and checks the phone's OAuth metadata.
2. In the open Claude Code session type `/reload-plugins` (a server added while a session is open does not show in it until then; if it still does not show, open a new session), then run `/mcp`, choose **secondphone** (or the name `connect` printed, such as `secondphone-2` for a second phone), then **Authenticate**. Check the entry with `claude mcp get secondphone`. _[screenshot: claude-mcp-authenticate]_ <!-- capture: claude-mcp-authenticate -->
3. Your browser opens the phone's consent page. With the cable still in after `setup --usb`, press **Approve on the phone instead**: the cable approves it. Otherwise, on the phone's Home tab tap **Connect a new AI** and type the code it shows into the consent page. The code lasts 10 minutes; never paste it into a chat. _[screenshot: consent-page]_ <!-- capture: consent-page -->
4. Back in Claude Code: `claude mcp list` shows secondphone as connected. Ask: *Call phone_status*.

- Tokens: access 30 days, refresh 90 days from last use. Claude Code refreshes them, so you sign in again only if you revoke it or leave it unused for 90 days.
- Remove: `secondphone uninstall --agents` or `claude mcp remove secondphone -s user`.
