# SecondPhone design

The owner should be able to tell whether this phone is reachable at a glance. Put the connection state first, keep the relevant action next to it and give sensitive decisions their own space. Use the product name **SecondPhone** in English and **세컨폰** in Korean. English is the fallback.

## Screens

- **Setup** shows progress through five checks. Expand the current step with its purpose and one Android action. Keep completed steps compact. Explain restricted settings only when they apply. Preserve the option to finish later when the link is ready.
- **Home** starts with the app mark, name and Settings button. The status card comes first, followed by any outstanding warnings or update, the **Connect a new AI** action (a code appears for 10 minutes after a tap) and MCP URL, paired AI, protection and activity. Group each value with its own actions. Keep individual revocation next to the client and mass revocation beside the list heading.
- **Settings** opens with a Back button. System Back also returns home. Keep a network change and its restart action together. Keep screen timeout, webhook delivery, scripts, updates and system checks in separate sections. Show legacy transport controls only in their existing mode. Use native switches, editable fields, scrolling and confirmation dialogs.
- **Ready for standalone use** appears in the connected status card only when all five checks pass. Tell the owner they can unplug USB and switch off wireless debugging. Keep the phone powered and online. After reboot, unlock once to let the bridge use its private app data. A secure lock may still require the owner for screen control.
- **Browser consent** identifies the client, destination or request code and requested permissions before asking for a pairing code. Show the existing scope choices only for a control request. Keep the warning for Device Flow, the optional browser session and every available decline action visible. Place errors at the field that needs attention.
- **Owner approval** at `/approve/<id>` starts with sign-in when required. Keep the requester, policy, complete scrollable script and existing decisions visible. Changes require explicit submission. The phone serves JSON at `/` and `/health`. Neither is a landing page.

## State

`MainUi.of` derives one status from bridge events. `MainActivity` gives it a heading, symbol, background, short detail and the relevant action. A polite live region announces title changes. The decorative symbol adds no duplicate announcement.

| Status | Appearance | Meaning |
| --- | --- | --- |
| Connected | Blue check on blue tint | Listener ready and transport online. Detail shows mode, client count and TLS. |
| Offline | Minus on slate | The connection is down. A cached MCP URL can still be visible. Explain automatic reconnection. |
| Paused | Pause bars on amber | The owner suspended remote access and webhooks. Offer Resume. |
| Waiting | Spinner on a plain surface | Connection, listener or certificate is being prepared. Show certificate progress when available. |
| Retrying | Spinner on amber | Certificate provisioning failed and will retry. Show the reason. |
| Attention | Amber symbol and specific heading | An owner action such as sign-in or configuration is needed. Offer that action directly. |

## Palette

Android uses `res/values/colors.xml` and `res/values-night/colors.xml`. The companion themes switch system bars and native controls with the system setting. Browser pages share `consentHeadStyle` in `tsfunnel/authorize.go` and follow `prefers-color-scheme`. The owner page adds layout rules in `owner_web.go`. Keep shared roles in sync.

| Role | Light | Dark | Use |
| --- | --- | --- | --- |
| Ground | #F3F6FA | #10141C | Window, input and metadata inset |
| Surface | #FFFFFF | #1C2330 | Cards, dialogs |
| Control | #EDF1F7 | #2C3647 | Secondary buttons |
| Divider | #E7EBF1 | #333E50 | Within a group |
| Outline | #7D899C | #7D8DA5 | Input boundaries |
| Ink | #162235 | #F5F8FF | Titles and values |
| Secondary | #506076 | #BDC9DB | Supporting text |
| Hint | #59697D | #A7B5CA | Hints and captions |
| Accent | #145BDE | #8DBAFF | Links, focus, active controls and connected state |
| Primary | #165FDF | #2364DC | White text on a blue action |
| Active | #E6F0FF | #1B345A | Connected and selected surfaces |
| Offline surface | #E5EAF2 | #273140 | Offline card |
| Caution | #8B4705 | #FFCA80 | Pause, warnings and recovery |
| Caution surface | #FFF2DA | #402E1C | Warning and pause backgrounds |
| Caution border | #F6D9A5 | #624723 | Inline Android warnings |
| Danger | #B33241 | #FFA1A8 | Revoke, delete and destructive confirmations |

Use one blue accent. Reserve amber and red for meaning. Pair every status with text. Maintain at least 4.5 to 1 contrast for normal text and 3 to 1 for control boundaries and focus. Check both themes with `SurfaceTest` when changing the palette.

## Type and layout

- Use the system sans family. Android uses 30sp for status, 26sp for the Settings title, 25sp for setup, 22sp for the product name, 19sp for card headings, 16sp for row titles and 14sp for details and actions. Use bold for large headings and medium weight for controls.
- Use monospace for the 28sp pairing code, URLs, machine-readable values and code. Let long addresses and names wrap. Use a scrollable field when a value must be edited on a single line.
- Center a scrollable Android column up to 600dp wide. Allow for system bars, cutouts and the keyboard. Use 16dp outer gutters, 12–14dp between cards, 20dp padding inside a card, 24dp card and dialog corners and 14dp button and field corners. Keep primary controls at least 48dp high.
- Below 360dp width or above 1.15 font scale, reduce card padding to 16dp and stack the status action, paired buttons and longer row actions. Test at 320dp with 1.3 font scale. Keep all content reachable by scrolling.
- Browser cards are at most 520px wide or 720px for script review. Use 20–36px padding, 24px corners, 1rem body text, 1.375–1.75rem headings and 50px minimum button height. Stack metadata below 421px. Keep native radio, checkbox and select behavior, visible keyboard focus and reduced-motion support.

## Private by default

- Keep the pairing code excluded from accessibility and redacted by `PhoneAccessibilityService.ownSafe`. Describe actions by field name only. Keep sensitive clipboard handling, password input types and webhook redaction intact.
- Disable recents screenshots on API 33 and newer. Retain `FLAG_SECURE` on API 30–32. Use only synthetic or masked screenshots for review.
- Keep every OAuth field, existing grant default, request validation, rate limit, CSRF check and response security header. Escape all client data, script content and errors. Never echo a submitted code. Remembering a browser is opt-in.

## Artwork

Use the approved originals in [docs/brand](../docs/brand/). Preserve the aspect ratio and the padding of the adaptive layers.

- The launcher uses the supplied 108dp foreground and monochrome artwork over coral `#FF6B57`. Legacy square and circular icons use the full 48dp artwork. All three launcher variants ship at mdpi through xxxhdpi.
- The header uses the transparent mark at 36dp. The 24dp notification icon uses the white silhouette with transparent cutouts so Android can apply its own tint.
- Browser consent, Device Flow and script approval share the 44px rounded logo from `/logo.png`. Serve the supplied 32px favicon, ICO, 180px touch icon and 512px MCP icon at their own routes. The SVG embeds the same 512px image and preserves its proportions. The browser needs no external asset request.

## Active control

Center the pause button 4dp below the status bar or camera cutout, whichever extends farther. At normal font scale it is 28dp high with a 16dp mark, 12sp white text and a gently pulsing 6dp coral dot. The 60% black background gives white text 5.74 to 1 contrast over white and 21 to 1 over black. Truncate a long client name before truncating the localized action.

- After three seconds without a new action, shrink the button and its touch area to the mark and dot. Keep the client name and pause action in the accessibility description. Expand on the next action, even from the same client.
- The coral edge fades to transparent within 2dp. It shares a non-touchable window with the cursor. Only the separate button accepts taps. It never takes focus and hides when a remote gesture crosses it. Both windows use the existing title filter and disappear for a phone screenshot.
- The foreground notification keeps its connection status. Its title shows the authenticated screen owner during control, including when the optional visual indicator is off. Prefer the OAuth display name. Only use a cached name that matches the same authenticated ID. Fall back to a localized generic name when unidentified.
- The label and notification both pause through the existing phone switch. The notification uses an immutable intent to the private service. Pausing twice stays paused. Resume from the app. Clear the active name on release, expiry, interruption, protection or pause.
