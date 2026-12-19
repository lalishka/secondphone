# Claude Duet

[한국어](./duet.ko.md)

Duet uses the connectors of your Claude account, so adding SecondPhone on claude.ai is enough.

1. claude.ai → Settings → Connectors → **Add custom connector**. _[screenshot: claude-connectors]_ <!-- capture: claude-connectors -->
2. Name `SecondPhone`, URL `https://<phone-id>.sp.log8.kr/mcp` (Home tab → MCP URL). **Add**, then **Connect**. _[screenshot: claude-add]_ <!-- capture: claude-add -->
3. Consent page: On the phone's Home tab tap **Connect a new AI** and type the code it shows into the consent page. The code lasts 10 minutes; never paste it into a chat. _[screenshot: consent-page]_ <!-- capture: consent-page -->
4. In Duet ask it to call phone_status on SecondPhone.

- Remove: claude.ai → Settings → Connectors → SecondPhone → Remove.
