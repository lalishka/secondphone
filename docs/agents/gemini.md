# Gemini

[한국어](./gemini.ko.md)

Add SecondPhone once in the Gemini web app on a computer. Google calls it a **custom app**; after that it is available in the Gemini mobile app too.

1. Open gemini.google.com → **Settings** → **Connected Apps** (if it is not there: **Personal Intelligence** → **Connected Apps**). Under **Custom apps**, click **Add a custom app**. Some accounts show this as **Connectors** → **+ Custom** instead.
2. Enter the MCP server URL `https://<phone-id>.sp.log8.kr/mcp` (Home tab → MCP URL). Leave the Client ID and secret empty: Gemini registers itself (Dynamic Client Registration). Click **Next** and follow the screen.
3. Consent page: On the phone's Home tab tap **Connect a new AI** and type the code it shows into the consent page. The code lasts 10 minutes; never paste it into a chat. Or press **Approve on the phone instead** and tap the number the page shows. _[screenshot: consent-page]_ <!-- capture: consent-page -->
4. In a new chat type `@`, choose SecondPhone and ask for phone_status.

- Permission prompts: the window that asks to allow each tool comes from Gemini, not from SecondPhone. You can change it in Gemini's permission review screen so that it does not ask every time. Google's help does not describe that screen, and says Gemini requires manual confirmation for write actions, so some prompts may stay.
- Remove: **Settings** → **Connected Apps** → SecondPhone → **More details** → **Remove app** (**Disconnect** keeps it in the list). Menu names follow Gemini's current web app and may change.

## Gemini cannot see screenshots yet

As of 2026-12-22, Gemini on the web and in the mobile app does not get the picture from `phone_screenshot`. SecondPhone sends it the standard MCP way (an `image` block plus a text block with the size and rotation), but only the text reaches the model.

- **Can work:** ordinary apps, where the phone gives a list of buttons and text (nodes). Gemini reads that list instead of the picture.
- **Does not work:** screens without nodes, such as most games, and anything that is only in a picture.
- **Source:** the developer of another MCP server reports the same in [GemBridge issue #1](https://github.com/mingzi206-gh/GemBridge/issues/1): Gemini on the web drops `image` blocks before they reach the model, and `resource` and `resource_link` do not help. Google has not officially confirmed this, as far as we know.
- **Instead:** use an AI that can open the picture. The Antigravity CLI ([agy](./agy.md)) runs Gemini models too. It saves the picture to a file and gives the model the path; the model then opens the file. If it says it got no image, ask it to open the saved file.

## Who can use it

From [Google's help page](https://support.google.com/gemini/answer/17209137), read on 2026-12-22:

- You are 18 or over and in the US. It may still work elsewhere, but Google does not promise it.
- You sign in with a personal Google Account. Work and school accounts are not supported for now.
- **History** is on. Custom apps are unavailable when it is off.
- English only, in the Gemini mobile app and at gemini.google.com. You can add a custom app only on the web.

Google also says it does not control, monitor or secure third-party MCP servers, and that Gemini may share information from your chat and other available sources with a custom app.

## What has been checked

- Checked on 2026-12-22: Gemini on the web connected to one phone and read its status.
- Checked on 2026-12-22: Gemini on the web, asked to play a game, said it got only the size and rotation, no picture and 0 nodes. The mobile app was not tried separately.
- Checked on 2026-12-22: agy 1.6.1 with Gemini models, on a local test server that sends the same kind of blocks as SecondPhone. It named the random text, colors and position in 3 of 3 pictures after opening the saved file; in 2 more runs where it was told to use no other tool, it saw no picture. Not checked yet with agy connected to a phone.
- Not checked yet: tapping and typing, and reaching other phones through the [hub](../several-phones.md).
