# Antigravity CLI (agy)

[한국어](./agy.ko.md)

1. Register: `secondphone connect --agent agy`. It runs `agy mcp add --type http secondphone <url>`, saved in `~/.gemini/config/mcp_config.json`.
2. Start agy and ask it to call phone_status. If it opens a sign-in page: On the phone's Home tab tap **Connect a new AI** and type the code it shows into the consent page. The code lasts 10 minutes; never paste it into a chat. _[screenshot: agy-signin]_ <!-- capture: agy-signin -->
3. If agy reports 401 and offers no sign-in, your agy version has no MCP OAuth yet: use the Pickle-style prompt from `secondphone connect --agent pickle` instead.

- Remove: `agy mcp remove secondphone`.
