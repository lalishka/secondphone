# Meta Muse

[한국어](./muse.ko.md)

The connector belongs to your Meta account, so it then works from muse.ai and the app on every device.

1. Open muse.ai → Settings → Connectors → **Add custom connector**. _[screenshot: muse-connectors]_ <!-- capture: muse-connectors -->
2. Name `SecondPhone`, URL `https://<phone-id>.sp.log8.kr/mcp` (Home tab → MCP URL). Save, then **Connect**. _[screenshot: muse-add]_ <!-- capture: muse-add -->
3. Consent page: On the phone's Home tab tap **Connect a new AI** and type the code it shows into the consent page. The code lasts 10 minutes; never paste it into a chat. _[screenshot: consent-page]_ <!-- capture: consent-page -->
4. Ask Muse: *Call phone_status on SecondPhone.* When Muse asks to allow the site, remember it for `log8.kr`.

- Remove: muse.ai → Settings → Connectors → SecondPhone → Remove. Menu names may differ by Muse version.
