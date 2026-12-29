# SecondPhone security model

SecondPhone lets whoever holds an approved token operate a real phone. This page says what stands between the internet and that phone in v0.1.0, and where the limits are.

`app/docs/security.md` is the more detailed document inherited from DroidPod. Where the two differ, this page is right.

## What is exposed

The phone has a public HTTPS address, `https://<phone-id>.sp.log8.kr`.

- `<phone-id>` is 26 base32 characters derived from the SHA-256 of the phone's ed25519 public key. It is not guessable, but it is not a secret either: the phone's certificate puts the name in public Certificate Transparency logs.
These routes answer without a token:

- `/` and `/health`, with only `{"ok":true,"service":"secondphone"}`;
- the icon files (`/favicon.ico`, `/icon.png` and the like);
- the OAuth routes: the `/.well-known/` metadata, `/oauth/register`, `/oauth/authorize`, `/oauth/device`, `/oauth/verify` and `/oauth/token`. Approving a client on them requires the pairing code from the phone;
- `/file/<secret>`, one file for a short time, after an AI with control asked for it ([Files](#files)). Any other secret gets the same `404` as a page that does not exist.

Every MCP request to `/mcp` requires an `Authorization: Bearer <token>` header with a token issued to an approved client. A request without a valid one gets `401`. The scheme name is matched case-insensitively; the token is not.

Knowing the address is therefore not enough to operate the phone.

## Pairing

- A new client is approved on a consent page in a browser, with the **6-digit pairing code** shown on the app's Home tab.
- The consent page lets you approve a client with control (`phone:read phone:control`) or as read-only (`phone:read`).
- Wrong codes lock pairing, for up to 15 minutes at a time. **Unlock** in the app lifts the lock; **New** issues a fresh code. Neither disconnects existing clients.
- Tokens stay on the phone as hashes and with the client. The published relay code never sees them; a relay operator who obtained a certificate for the phone's name could ([what the relay can and cannot do](#what-the-relay-can-and-cannot-do)).
- **One approval lasts until you disconnect.** An access token works for 30 days; the refresh token that renews it has no end date and stays the same (since 0.4.7). Updates and reboots keep both. Only **Revoke** on that AI or **Revoke All** ends them, at once. Up to 0.4.6 each use replaced the refresh token, and a replaced one that came back after 60 seconds disconnected the whole AI; an AI that starts each job from its first copy was cut off after one job. That check also was how a copied refresh token could be noticed. It is gone, and OAuth 2.1's advice to replace refresh tokens is knowingly not followed.
- **If tokens leak** (from the AI's side, or the phone's storage as a whole), whoever holds a refresh token can use the phone as that AI until you disconnect it: press **Revoke** on that AI, or **Revoke All**, and pair again. SecondPhone does not detect the copy by itself. An AI registered with a client secret has to send it as well.
- **Updates need two keys.** An update installs only when the APK carries the release signature (CI) and the maintainer's separate Ed25519 approval names its exact bytes. Neither key alone ships an update. **Limit:** key 2 is a file on the maintainer's MacBook, whose account can also push tags; whoever controls that account (malware, or an AI session running without prompts) holds both. Approving runs no code from the tagged tree, and the commit's content still rests on a person's review. Details, the threat model and key rotation: [updates.md](updates.md).

## One-tap approval on the phone

Since 0.3.1 the consent page also has **Approve on the phone instead**. The browser shows two digits; SecondPhone on the phone shows the request (return address, access and client name, each in its own field) with three two-digit numbers, and the owner taps the one the browser shows. The 6-digit code still works and stays the fallback. Code: `app/tsfunnel/phone_approval.go`, tests in `phone_approval_test.go` and `PhoneApprovalTest.java`.

Threats and what stops each:

| Threat | What stops it |
|---|---|
| Anyone who knows the phone's address (it is in public certificate logs) floods the owner with approval prompts | A request is taken only while the owner's pairing window is open: the owner tapped **Connect a new AI** in the last 10 minutes (or an AI did, where the owner [opened SecondPhone's screen to AIs](#ais-on-secondphones-own-screen)). Outside it the page answers "tap Connect a new AI first" and nothing reaches the phone |
| A stranger races the owner inside the window, hoping the owner taps without looking | One request waits at a time. A second request while one waits drops both and turns phone approval off for 10 minutes, so the owner's browser says so and the owner falls back to the code. The prompt also names the return address, which a stranger cannot fake: PKCE sends the code only to a redirect the client registered, which is its own. An address that is not `https` shows its scheme. The client name is whatever the sender chose: it is kept as one short line of characters that can be seen, and shown below the other fields as not verified |
| A careless tap approves the wrong request | The owner must tap the number the browser shows, out of three. A wrong number declines the request and counts as a wrong pairing code (the same lock as wrong codes) |
| An AI that already controls the phone approves a new client, or its own wider access | The prompt is a dialog in SecondPhone's own window. The accessibility service refuses to tap or capture SecondPhone's screens for a remote client (`protected_ui`) unless the owner [opened them to AIs](#ais-on-secondphones-own-screen), the window is `FLAG_SECURE` until then, and every button ignores taps passed through an overlay (`filterTouchesWhenObscured`). The answer reaches tsfunnel only over the loopback control API sealed with the per-launch secret. An AI also cannot open the window: only a tap on **Connect a new AI** does, on that same screen (approval over USB works without it: see Approval over USB). On a screen the owner opened, an AI's tap opens the window and answers the prompt like the owner's, also while **AIs connect other AIs** is off. The one exception besides that screen is the switch **AIs connect other AIs**, on for a new install: see [Approval by a connected AI](#approval-by-a-connected-ai) |
| A link preview, or another page, approves by loading a URL | Nothing approves on GET. The browser holds a secret wait id; the app answers with a different reference it never shows the browser |
| A stale approval is used later | A request expires after 3 minutes; an approved one can be collected for one more minute, once. Approving closes the pairing window. Pause, Revoke All and a closed window all refuse the answer |

What it does not stop: an owner who taps whichever number matches without reading the client name or the return host. The fallback is the 6-digit code, which proves the person at the browser can see the phone.

## Approval over USB

Since 0.3.2, `setup --usb` also approves the AI's sign-in over the cable. The person presses **Approve on the phone instead** on the consent page, as for one-tap approval; instead of the owner tapping the number, `secondphone approve` (started by setup, and runnable by hand) answers through adb. Since 0.4.0 it answers only for the browser on the computer that holds the cable: see the second row below. `--wifi` and `--phone-only` keep the tap on the number, and the 6-digit code stays the fallback everywhere. Code: `app/tsfunnel/usb_approval.go`, `UsbApprovalProvider.java`, `lib/usb-approval.js`; tests in `usb_approval_test.go`, `UsbApprovalTest.java`, `GesturesAndKeysTest.java` and `test/usb-approval.test.js`.

**Why the cable counts as the owner.** adb reaches a phone only after someone unlocked it, switched on USB debugging in Developer options and tapped **Allow** on the phone for this computer's key. That person is the owner, or someone the owner let in. Whoever has that has much more than an approval already: adb can install apps, grant permissions and tap anything on the screen. Approval over USB gives them nothing they could not take; it just stops asking them to tap a number they can already tap.

**The one path.** The app's `UsbApprovalProvider` answers only the adb shell: Android refuses the call unless the caller holds `DUMP` (the shell does, apps do not), and the provider checks the Binder UID is exactly 2000. The app's own UID, and any shell the app starts (it runs as the app's UID), is refused. The provider forwards to `/control/usb-approval` on the loopback control API sealed with the per-launch secret; the public listener has no such route and no MCP tool reaches it.

| Threat | What stops it |
|---|---|
| A remote AI approves another AI, or itself, by tapping the prompt | It has no adb. Its taps do not reach SecondPhone's own screen (`protected_ui`) unless the owner [opened it to AIs](#ais-on-secondphones-own-screen), and nothing it can call (MCP tools, scripts, `phone_open_url`) runs a shell or calls a content provider. Apps on the phone are refused by the UID check. This assumes the AI cannot get an adb shell by itself: see the limit below the table |
| A stranger's request is approved instead of the person's at the computer | The computer makes a one-time ticket and arms the phone over adb with its SHA-256 only. It opens `/oauth/usb-claim?t=<ticket>` in its own browser; the phone spends the ticket and gives that browser a cookie (`HttpOnly`, `Secure`, `SameSite=Lax`, path `/oauth`). Only a request parked from that browser is "bound", and only a bound request that started after the arm can be approved over adb, by its ref. A client's name plays no part: anyone can register any name. Arming does not open the pairing window, so a stranger who asks the phone meanwhile is told to tap Connect a new AI first, the same answer as when nothing is armed. A bound request is never dropped as contested by a stranger's: it replaces a stranger's waiting request, and a stranger's that comes after it is refused. Before 0.4.0, the watcher approved whichever request was waiting, a stranger's included (fixed after the 2026-12-21 review) |
| An arm stays live after the AI is in | One arm approves one request. Any approval ends it: over USB, by the 6-digit code, or by a tap on the phone. So do `secondphone approve --off`, Pause, Revoke All and 30 minutes (time to add a connector in a web app). A computer that cannot open a browser is not armed: the person taps the number instead |
| A stale request is approved later | The request itself still expires after 3 minutes, and the arm after 30. A closed pairing window refuses the answer |

**Limit: adb from the phone itself.** An AI with control taps the phone's screen like a person. Where Developer options are on (they are after a USB setup) and an adb client app is on the phone or can be installed from a store, it could switch on Wireless debugging, pair that app by reading the pairing code from the screen, and so get the adb shell (uid 2000): then arm, approve, `by_ai` (the switch **AIs connect other AIs**), `hub_pin`, resume and update mode are open to it, and a hub pin stays after the AI is revoked (it shows as "<hub> (hub)" in Connected clients). SecondPhone does not block the Developer options or Wireless debugging screens on its own: telling them apart from the rest of Settings depends on each maker's screens and language, and a block that misses some would only look safe. To close it, add Settings to **Protected apps** (the AI then cannot open Settings at all), turn Developer options off after setup, or leave no adb client on the phone. Not checked on a phone yet (확인 필요): whether each maker's Wireless debugging asks for more than the code.

What a stolen or compromised computer that the phone trusts over adb can do: approve one AI while the cable is in and the phone is unlocked. It could already do far more over adb, so the defense is the same as for adb itself: revoke USB debugging authorizations in Developer options, and use **Revoke All** in SecondPhone. A malicious adb client (any program on that computer) has the same reach. Nothing here works over the relay or the network: without the cable, or Wireless debugging paired by the owner, there is no adb shell.

## Approval by a connected AI

Since 0.4.12 the owner can let AIs that are already connected look after connections: the tool `phone_connections` lists who waits and who is connected, approves, declines and revokes. **One switch for each phone, AIs connect other AIs:**

- **On for a new install.** The page every approval goes through, the approval on the phone and `setup` say in one line that a connected AI can approve others, and where to turn it off.
- **Off on a phone that updated from a version without it.** An update never changes this by itself. One notification and a card on Home ask the owner; the notification only opens the app, because an AI can read and tap notifications. The answer is a tap on SecondPhone's own screen, where an AI's taps are refused unless the owner [opened it to AIs](#ais-on-secondphones-own-screen). While it is closed, one that was already on its way when that screen came up is dropped, also on the switch itself, and the screen says so.
- **New install** means both: SecondPhone had saved nothing yet, and Android has never updated it (`DroidPodApplication.initializeConnections`, before anything else of the app runs). In doubt it counts as an update. Clearing the app's data on a phone that was never updated makes it new again.

Change it with **AIs connect other AIs** under **Protection & activity** on the Home tab, or over the cable: `secondphone approve --by-ai on|off --serial SERIAL`. While it is on, the phone does not ask again: it shows a notice and writes who did it in the activity log. If the phone cannot save the change (no storage left), it says so: an off then holds only until the app restarts, and an on is taken back. Code: `app/tsfunnel/connections.go`; tests in `connections_test.go`, `connections_chain_test.go`, `hub_ai_approved_test.go`, `AgentConnectionsTest.java`, `ConnectionsDefaultTest.java` and `test/usb-approval.test.js`.

**Why a tool, and not SecondPhone's screen.** SecondPhone's own screen is closed to AIs by default (`protected_ui`), and connecting an AI should not need it open: that would hand over every other switch as well. The tool can do these four things and nothing else.

| Threat | What stops it |
|---|---|
| An AI that is not connected lets itself in | The tool needs a token with `phone:control`. A read-only AI is refused (`insufficient_scope`) |
| An AI turns the switch on | No tool, script or hub reaches it: only a tap on SecondPhone's screen, where an AI's taps are refused unless the owner [opened that screen to AIs](#ais-on-secondphones-own-screen), and the adb shell (uid 2000) |
| A stranger's request is approved instead of the one the user asked for | The approving AI must give the two digits the new AI's consent page shows. `list` never contains them, nor the three choices the phone shows. It gives the return address, and says the client name is not verified. Requests are taken only in a window: the owner's, or the 10 minutes `open` starts. Two requests at once still drop both |
| An AI guesses the number | 3 wrong numbers drop the request, 6 in an hour stop that AI, 12 in an hour stop all of them (`too_many_tries`), also with the right number. They do not lock the owner's 6-digit code |
| Secrets leak through the tool | Answers and logs hold no pairing code, token, number or wait id |
| An approval outlives the access it came from | The phone remembers which AI let a connection in. Revoking that AI, on the phone or by another AI, also ends every connection it let in, with its tokens, saved scripts and running calls. Revoke All, Pause, revoking the approving AI and switching off close the window and drop an approval its browser has not collected yet. Turning the switch off keeps the connections that are already in; revoke them if you do not want them |
| One tricked AI starts a chain, or throws the others out | One step only: a connection an AI let in can use `list` and nothing else of this tool (`approved_by_ai`), until the owner approves it. An AI may approve and revoke 6 times an hour, all of them together 12 times (`too_many_changes`) |
| The owner does not notice | One notification for each approval and revoke, with the names on lines of their own. **Connected clients** says "Approved by an AI" with its name, **Recent activity** says who did it, and `list` gives `approved_by` |
| An AI cuts itself, or the hub it came through, off | Refused (`own_connection`) |

**Why one step.** The owner approved the first AI. An AI that one let in was approved by nobody the owner chose, so it gets the phone but no say in who else does. Without this, revoking one AI would have to undo a tree, and a stranger who was let in could first revoke the owner's own AIs. What it costs: a user who wants that AI to approve others approves it once on the phone.

**Through a hub, both switches count.** For `phone_connections` with `device`, the switch of the phone the call is for decides. A connection that an AI let in on the hub reaches a phone behind it only while that phone's own switch is on; otherwise the phone refuses every call from it, also reading (`hub_ai_approved`). The hub signs into each call whether an AI let the caller in, and the phone behind it decides. A phone older than 0.4.12 does not know that mark and refuses such a call too. Connections the owner approved on the hub reach the phones behind it as before. Revoking an AI on the hub also ends what it let in on the phones behind it: the hub writes each such approval down before it sends it, and asks again until the phone has answered.

What it does not stop: with the switch on, an AI that was tricked, for example by text on a screen or a web page that also names the number, can let another AI in with control, or revoke one. The two digits prove that the approving AI saw the consent page, not that the user wanted that AI. **An AI let in this way can use the whole phone until someone revokes it or the AI that let it in**, and what it did or read by then is not undone. The phone tells the owner afterwards, it does not ask first, and an AI with control can also dismiss notifications; the activity log stays. If the hub can no longer reach a phone behind it, what was let in there stays until it is revoked on that phone; unpinning the hub there ends it too. The hourly limits start again when the app restarts. In doubt use **Revoke All**, and leave the switch off on a phone where this matters more than the convenience.

## AIs on SecondPhone's own screen

SecondPhone's own screen is closed to AIs: they may read its tree, with the secrets left out, but not tap, type, scroll or capture it, nor open the app. Since 0.5.0 the owner can open it with **AIs use SecondPhone's screen** (Home, **Protection & activity**). It is off by default, also after an update, and a refusal names the switch so that the AI can tell its user.

**What the owner accepts by turning it on.** An AI with control can then do here what the owner can: approve or revoke a client (also while **AIs connect other AIs** is off), change the protected apps or switch their protection off altogether, move the relay, clear the activity log. An AI that was tricked can do it too, and a client approved on this screen counts as approved by the owner. Recent activity and problem reports can be read as well. It is one switch for the whole screen, because a list of exceptions would be hard to keep right and harder to explain.

| Still closed | How |
|---|---|
| The pairing code | Left out of every tree, as before. On the screen it is drawn on a secure surface of its own (`SecretText`), which Android leaves black in every screenshot, recording and recents picture, while the rest of the window is captured. Android 8 through 10 refuse the owner's own screenshot while such a surface is up, so there the code is folded away until someone taps **View**, and an AI that taps it still gets black. An AI's tap on **Copy** is refused, or it could paste the code where no mask is |
| The webhook's address and secret | Left out of every tree. Both fields show dots only, without the last typed letter, to the owner as well, and Android offers no copying from them |
| Everything while paused | The pause is checked before every input and capture, as anywhere else. A tap from right before the pause does not press **Resume** |
| Turning on **AIs use SecondPhone's screen** and **Resume by an AI** | Only the owner's hand (`OwnerTap`). A touch or key made while an AI's input ran or within a second after counts as the AI's, however late its click is handled, and so does a click that our own accessibility service marked. Everything else is the owner's, also through another accessibility tool such as TalkBack; right after an AI's input the owner taps once more. No tool turns them on; `phone_settings` only turns them off |
| The hour of **Hub calls: 1 hour after opening** | An AI's tap does not start it, and an AI that switches the limit on here only limits: the hour stands for the owner being there |
| The phone's own approval pages in a browser | `phone_open_url` and `phone_intent` still refuse them. They are web pages, not this screen |

The masks go up first; the switch is saved only once every SecondPhone screen that is up has shown them, also one that Android makes anew meanwhile (`OwnScreenGate`). They come down after it is off. Through a hub, the switch of the phone the call is for decides.

What it does not stop: an app on the phone that gives the AI an adb shell ([the limit above](#approval-over-usb)). Not checked on every maker's phone (확인 필요): that its Android leaves a secure surface out of the picture, as Android's own does.

## Settings an AI may change

Since 0.4.12 an AI with `phone:control` can change some settings through `phone_settings`, so that a phone far away needs neither a cable nor a tap: the switch of each script and recipe, how the app updates, a few of the app's switches, and the relay. There is no extra switch: such an AI can already run scripts, start an update and use the whole phone. Each change is in the activity log with the AI's name and shows one notice. Code: `app/tsfunnel/settings.go`, `relay_trial.go`, `hub_relay.go`; tests next to them and in `AgentSettingsTest.java`.

**Still the owner's alone, as far as this tool goes:** protected apps, the first approval on a phone without any connected AI, ending a Pause unless the owner allowed that, the webhook, clearing the activity log, turning the control indicator off, and loosening a switch that says what AIs may do. An AI may only make those stricter (AIs connect other AIs, AI updates, resume by an AI, updates through the hub and AIs use SecondPhone's screen off; hub calls limited to an hour), and cannot undo that either.

| Threat | What stops it |
|---|---|
| A wrong relay address cuts the phone off | The phone keeps the old relay and connects to the new one next to it. It moves only after a connected AI's call has arrived through the new address, which proves DNS, relay, certificate, sign-in and tool call. A failure, 30 minutes without that call, Pause, Revoke All or a restart leave it where it was |
| Moving the hub cuts off every phone behind it | The same proof is needed for the hub, by an AI that reached it at the new address, so moving a hub is allowed and not refused. The phones behind it follow no address of the hub: they know it by its key |
| An AI is talked into a relay that someone else runs, which could read what passes | It chooses only between the public relay and those the owner has set on this phone, by the whole normalized name and port (`relay_not_allowed`). `tsfunnel` and the app both check. Redirects are not followed |
| An AI that another AI let in changes settings | Refused (`approved_by_ai`), directly and through a hub; it only reads them |
| A phone behind the hub gives the address of another phone | The hub takes only an address whose first label is derived from the same phone's key, and only after whatever answers there has signed a one-time request with that key. The label alone is public, and anyone can put it before a domain of their own |
| An AI has the phone update itself although the owner keeps updates from AIs | While **Let agents update SecondPhone** is off, an AI only makes the update mode stricter: automatic, tell me first, off (`owner_only`) |
| An AI that is revoked leaves the phone on a relay it was trying | The trial ends with that AI. Trying a relay counts against the hourly limit of approvals and revokes |
| A hub turns updates off on a phone that does not take them from it | Refused (`hub_cannot_update`) |
| A read-only AI, a revoked one, or one during Pause changes something | Refused before anything is read or changed |

What it does not stop: an AI that was tricked can switch on a script the owner had switched off, turn updates off, or move the phone back to a relay the owner has used before. **Whoever runs a relay and its domain can get a certificate for the phone's address there and so read and change what passes** ([below](#what-the-relay-can-and-cannot-do)), so a relay you once set on the phone stays a choice for your AIs until you take it off the list: **Settings**, Network, **Relays your AIs may choose**. The notice and **Recent activity** show the change; the Settings screen changes it back.

## Turning accessibility back on

Android can turn an app's accessibility service off by itself. Without it an AI sees and touches nothing, and until 0.4.12 somebody had to pick the phone up. `phone_restore_access` turns it on again.

**The permission.** Setup, `doctor` and `update` over the cable run `pm grant` for `android.permission.WRITE_SECURE_SETTINGS`. Android gives it to an ordinary app only over adb. It is strong: an app holding it can change every secure and global setting, such as which accessibility services run, which keyboard is used, or USB debugging. If somebody took over SecondPhone's code, they would have that too. Each of the three commands says when it gives the permission or the phone refuses it; `update --check` does not give it.

**What SecondPhone does with it.** `AccessRestore.java` is the only code that writes a setting, and it writes two: its own entry in `enabled_accessibility_services` (other services in the list stay) and `accessibility_enabled`, to 1. The tool takes no arguments, so a caller cannot name a setting, a value or another service; a test searches the app's source for any other write. It needs `phone:control`, is refused during Pause, and is in Recent activity.

An approved AI can already change settings by tapping in the Settings app, as you could. This permission gives it no other way to do so.

**What you turned off stays off.** Android does not say who turned a service off, so SecondPhone works it out:

| What happened | Counts as | Turned back on |
|---|---|---|
| Switched off while Settings, or another app that can change it (a maker's device care), was in front or used in the last 30 seconds | You | No (`accessibility_off_by_owner`) |
| Switched off with the screen off, or with no such app in use, and none of the rows below | Android | Yes |
| **Force stop**, or **Stop** under Active apps (Android 11 and newer), also after Android had switched it off | You | No |
| An accessibility shortcut (volume keys, button or gesture) is set for SecondPhone | Not known | No (`accessibility_off_unknown`) |
| Switched off with the screen on while the system UI (quick settings, navigation buttons) was in front or used in the last 30 seconds | Not known | No |
| Gone from Android's list without the service being told, also after an app update | Not known | No |

Where this is wrong:

- Android turning the service off while Settings is open counts as you, and so does a maker's battery manager that force stops the app. The service then stays off until you turn it on.
- Something that switches it off from outside, such as adb, an app of the maker that is not in front, or a security scan in the background, counts as Android.
- Android 8 through 10 do not say why an app ended. Once the app has restarted there, "Android" becomes "not known".
- Android 15 and newer keep some shortcut settings from apps. That is why the system UI in use counts as "not known"; a shortcut on a keyboard key is not noticed.
- A phone set up without a cable, or updated to 0.4.12 without one since, has no permission. The tool then only says what to tap (`restore_permission_missing`). One `secondphone doctor` over the cable adds it.

**Notification access is different.** Android lets no app allow it for itself, not even with this permission. The tool reconnects a listener you allowed that lost its connection. If notification access itself is off, it says so and changes nothing.

**Taking it back.** `adb shell pm revoke dev.sweetheart.secondphone android.permission.WRITE_SECURE_SETTINGS`, or uninstall the app. Everything else works without it. The next setup, `doctor` or `update` over the cable gives it again.

## Files

From 0.5.0 on, with `phone_file` an AI that has control moves files between its computer and the phone. The tool makes an address, `https://<phone>/file/<secret>`, and the AI's computer sends or fetches the file there with `curl`. TLS ends on the phone as for everything else, so the relay sees the size and the time and not the file. Code: `app/tsfunnel/files.go`, `files_tool.go`, `files_answer.go` and the app's `FileTransfer`.

**The address needs no token**, since a command line is no place for the AI's token. It holds instead:

- 256 random bits, kept in memory only and in no log. Wrong ones all get the same `404`, slower as they add up.
- One file in one direction. To the phone, only the bytes whose size and SHA-256 the AI named are kept. From the phone, only the file that was chosen.
- 10 minutes to start, one hour at most, and it ends when the file is through. Pause, revoking that AI, **Revoke All** and a restart of the app end it at once, also in the middle.

If an address leaks before it is used: one to the phone lets nobody put another file there, only get in the way. One from the phone gives that single file to whoever comes first. Neither opens the phone.

**To the phone.** Photos and videos go to `Pictures/SecondPhone` and `Movies/SecondPhone`, everything else to `Download/SecondPhone`. The name is cleaned, and no path in it counts. A file counts as a photo or a video only if its first bytes are of the very format its name says; otherwise it is a plain file in Download. SecondPhone opens and installs nothing: an APK or a web page lies there like any download. On Android 8 and 9 the phone's own save window opens instead.

**From the phone.** The AI opens Android's file picker and chooses one file on the screen; it cannot ask for a path or a list. SecondPhone holds no storage permission for this. On a locked phone it opens neither this window nor the save window of Android 8 or 9, not even past a lock screen that needs only a swipe (`device_locked`).

- Before the first byte leaves, the phone shows a notice with the file's name and the AI's; the lock screen shows only the AI's. Recent activity keeps the direction, that a file began to leave, and whether it went through or was stopped with how much had moved; not the name. If SecondPhone cannot show notices, no file leaves (`notice_needed`).
- **Only a file the asking AI taps itself is sent.** Android does not say who tapped, so two things have to fit: that AI's own `phone_click` was running or ended less than a second ago, and what it pressed, normally the file's row, shows the name of the very file that came out. Anything else, such as your own tap, another input of the AI, or a choice made with a button that does not show that name (the preview in a row is one), leaves the file on the phone (`picked_by_owner`). What is left: you tap a file in the same second as the AI taps one of the same name.
- **The window belongs to that AI's turn at the screen.** It closes when the AI gives the screen up, stops using it for 30 seconds or loses it to another AI, and with Pause. A file that was chosen before that is still copied.
- A file that a protected app hands out through the picker is refused. **A file that a protected app saved in Download or the gallery is not recognised**, and neither is one you put there.
- The answer is always a download (`application/octet-stream`), so a web page from the phone never runs at the phone's address.

**What this does not stop:** an AI that text on the screen has tricked can choose a file and take it. It could share or mail that file before too; now it is easier. The notice tells you afterwards, not before.

**On the same Wi-Fi** the file goes straight to the phone. While a transfer is open, the phone listens on a random port of its Wi-Fi address, with the same certificate. That door takes only connections that name this phone and answers only `/file/<secret>`; `/mcp` and the approval pages are not there. It closes with the last transfer and whenever the phone changes its network. The AI sees the phone's Wi-Fi address in the command.

**Limits:** 1 GB a file, 2 GB in 24 hours for each phone through the relay (counted ahead on disk, so a restart never lowers it), 2 files at once. The phone keeps 500 MB of its storage free: a file is refused when its two copies and everything promised to open transfers do not fit above that, and given up when something else fills the phone on the way. When they are used up, or the relay's operator has [switched files off](relay.md#files-and-the-months-traffic), only new transfers are refused. Working the phone, approvals, the hub and updates do not look at any of it. Files also leave the relay's connections to the rest: the relay lets one address hold 48 to a phone, and from 32 open ones on, whatever they are for, the phone closes those of files at once. A file goes on later where it stopped. What the phone cannot prevent: with all 64 connections of a phone in use, the relay closes one for a new one, also for a file, before the phone sees it: a resting one, or, for a new address when none rests, the one quiet longest. The client that lost it opens another with its next call; only when none of its address's connections rests is it [refused](relay.md#build-and-run-it-yourself) until one does.

**Behind a hub** the phone itself makes the address and the file does not pass the hub, so the AI sees that phone's address. The hub makes the command the AI runs by itself. From the other phone it takes only the address, which has to be that phone's own, and an id, numbers and names it has checked; it passes on no command and no advice that phone wrote. Unpairing the hub ends its transfers at once. **Revoking an AI on the hub, or pausing the hub, does not reach an address that the other phone has given already.** It goes on working for up to 10 minutes if nothing has begun, an hour at the latest. To end it at once, press Pause on that phone, or revoke the hub there.

## Several phones: the first phone is the hub

An AI connects to one phone, the hub. With `device` naming another phone, the hub sends the call on through the relay, end to end over TLS, signed with the hub's relay identity key (Ed25519). The code is `app/tsfunnel/hub.go`.

- **Pinned over the cable, or by an AI you let in on both phones.** The other phone accepts a hub's calls only after the hub's key was pinned there: by `secondphone hub add` through `UsbApprovalProvider` (adb shell, uid 2000), or since 0.4.12 with `phone_hub` ([below](#adding-a-phone-to-the-hub-without-a-cable)). No approval request is involved, so nothing can be picked by name. The phone pins a key only together with the address that key derives (`host = H(key).<domain>`).
- **No OAuth for a hub.** The AI's token never leaves the hub, and the hub holds no token of the other phone. Each call carries a signature over the target address, a time (±2 minutes), a one-time nonce and the body's SHA-256. A replay, another target, a changed body or an unpinned key gets 401.
- **Only by exact name.** No `device` means the hub itself. Anything that is not exactly a registered name, `all`, `*` or `전부` included, is refused. A call that came through a hub cannot be sent on again.
- **Who it was.** The phone records "<AI> via <hub>": the AI's name comes from the hub's signed call, the hub's name from the phone's own pin, so one hub cannot pass as another. Its scope is the AI's scope on the hub, capped by the pin (`--read-only` pins read only).
- **Pause stays with the phone.** `phone_resume` is refused through a hub, on the hub and again on the phone, and is not listed to a hub caller. A paused phone refuses hub calls like any other (503); a paused hub sends nothing on.
- **Only while you are around, if you want.** Off by default, a pinned phone takes the hub's calls whenever the hub names it. With **Hub calls: 1 hour after opening** on (the Access card on that phone), it takes them only for an hour, and refuses the rest with `hub_window_closed`. The hour starts when the owner switches it on or taps SecondPhone's own screen; an AI's tap does not start it, also where AIs may use that screen. The hour is kept by the core on that phone; the app sends the switch and the owner's taps (at most one a minute) over the sealed control link.
- **Cutting it off.** The pin shows on the phone as "<hub> (hub)" in Connected clients. Revoke there, Revoke All, or `secondphone hub remove` ends it at once, calls in flight included.
- **Limits.** The hub checks the other phone's TLS certificate like any client: whoever could get a public certificate for that phone's address could read and change the answers (they are not signed), though not change or replay calls. Used nonces live in memory, so a captured call could run once more within its 2 minutes if the phone restarts. `phone_update` is refused through a hub.
- **What a hub can do.** Whoever controls the hub's app can use every phone pinned to it with the pinned scope. Pin a main phone only when that is wanted, and consider `--read-only`; reading still shows the screen and notifications.

### Adding a phone to the hub without a cable

`phone_hub` (`app/tsfunnel/hub_join.go`) lets one AI that is connected to both phones tie them. A phone's address starts with a hash of its key, so the AI carries each phone's fingerprint to the other over two connections that exist already. The phone takes one hub, the one with that address, for 10 minutes. The hub then sends a request signed with its key; the phone checks key, address, signature, target, time and a one-time nonce, pins the key, and signs its answer, which the hub checks the same way before it adds the phone.

| Threat | What stops it |
|---|---|
| A third phone steps in as the hub or as the phone | Its key does not give the expected address. A relay in between can only pass the messages on or drop them: it cannot sign them |
| The request or the answer is recorded and sent again | One-time nonce, 2 minutes, and an answer names the request it belongs to |
| An AI gives a hub access that the owner did not want | It needs the owner's switch **AIs connect other AIs** on the phone to be added, `phone:control`, a direct connection and an AI the owner let in, on both phones. At most a few an hour |
| The tie gives more than the AI had | A pin made this way ends when the AI that allowed it is revoked there. What comes through it counts as let in by an AI: it neither connects others nor changes settings. A pin the owner made over the cable is left as it is, `--read-only` included. The phone remembers a hub that could only read when it is taken off, by whomever: tied again without the cable, it can still only read. `secondphone hub add` decides anew |
| A hub the owner has just revoked comes back | Taking a hub off, in whatever way, also ends the invite it came with. It takes a new `allow` |
| An AI takes apart a tie the owner made | `remove` does that only while **AIs connect other AIs** is on, on the hub and on the phone (`hub_tied_by_owner`). While it is off, only a cable could tie them again, so a phone far away would stay cut off. What an AI tied, an AI may always undo |

Undo it with `phone_hub` `remove` on the hub, or by revoking the hub on the phone. Each step is in the activity log of its phone and shows one notice. What it does not stop: an AI that was tricked while it is connected to both phones can tie them, and then every AI on the hub that the owner let in there reaches the other phone too. The hub needs no switch to add a phone, and the keys only prove that the address belongs to whoever answers: an AI that is given the address of a stranger's phone can add that one, and what is then sent to it by name goes there. The notice and `phone_list` show it.

## What the relay can and cannot do

The relay accepts TCP on port 443 and looks only at the server name (SNI) in the TLS ClientHello.

- For `<phone-id>.<domain>`, it copies the raw TLS bytes into that phone's tunnel. It does not terminate TLS and does not have the phone's certificate key.
- For the control host (`relay.<domain>`), it terminates TLS itself. This is where phones connect. A phone proves it owns its key by signing a fresh challenge, and gets the name derived from that key. Nobody else can claim a phone's name.
- The phone obtains its own certificate with the TLS-ALPN-01 challenge through the tunnel, from Let's Encrypt, or from Google Trust Services when Let's Encrypt's limit is reached and the relay offers it (see [relay.md](relay.md#certificate-limits)). From Google the relay orders for the phone, with an account of its own, the phone's name and no other: it sees the certificate request, which holds the public half of the key, and never the key itself. No shared secret is in the app. Google's [subscriber terms](https://pki.goog/repository/) apply to those certificates.

So a relay that only passes traffic on, as the published code does, **cannot** read requests, screens, messages, tokens or pairing codes. That depends on who runs it: the operator, or someone who has broken into the relay server or the domain's DNS, could choose to get a new certificate for a phone's name and sit in the middle.

The relay operator **can**:

- see the phone's IP address, each client's IP address, the phone's hostname, and the timing and size of traffic;
- drop or delay connections;
- obtain a new certificate for a phone's name, because connections to that name, including the certificate authority's check, arrive at the relay's port 443. Control of the domain's DNS is enough too. With that certificate they could stand between an AI and the phone, read requests, screens and pairing codes, copy tokens and use them to operate the phone. Neither the AI nor the phone would show an error. Such a certificate would appear in Certificate Transparency logs, but a wildcard one (`*.<domain>`, which needs DNS control) does not show the phone's name there.

What the relay writes down is less than what it can see: one line each time a phone connects or disconnects, with the time and the first six characters of the phone ID, and no IP address. When a connection limit is reached it also writes which limit, the time and, if known, the same six characters, at most one line a minute for each limit and phone, again with no IP address. When it orders a phone's certificate at the second certificate authority, or cannot, it writes that with the same six characters and the reason. It also keeps two files that only it can read: its account there, and the phone IDs with the times of their orders, which enforce the limits and are dropped about 120 days after the phone's last certificate. The log holds no secret. The public relay sets no time limit on that log; old lines are removed when the server's log storage reaches its size cap. The system's second copy (syslog) is rotated weekly and four old files are kept.

If you do not want to trust the operator of the public relay, run your own relay on your own domain. See [relay.md](relay.md#build-and-run-it-yourself).

## Controls on the phone

Only the owner can change protected apps on the phone, and revoke clients unless [AIs may](#approval-by-a-connected-ai).

- **Pause** (Home). It takes effect when it is pressed; the question that follows (**Pause SecondPhone?**) can only take it back, and only by the owner's tap on **Cancel**. Until the owner has answered, `phone_resume` is refused too. What a request had left to do is over, also after Cancel; a tap already on its way can still land ([details](control.md#pause)). While paused, webhooks stop and only minimal `phone_status` remains available. A pause ends only with **Resume** on the phone, or in its notification (on a locked phone, after unlocking; it ends no later pause) or `secondphone resume` over adb. Since 0.4.0 an AI cannot resume it unless you switch on **Resume by an AI** (Access card, off by default); then a directly connected AI with control can call `phone_resume`, never through a hub. Revoke a client to block it completely.
- **Revoke** and **Revoke All** (Home → Connected clients). The client loses access at once and must pair again with the code. The scripts it saved are deleted; where it had saved over someone else's script, the earlier version comes back. That includes scripts it saved through this phone, as the hub, on the phones behind it: the hub notes who saved what where, and has them deleted as soon as each phone can be reached. A phone still on 0.4.10 or older has no earlier version to bring back. Revoking the hub on a phone deletes everything that was saved there through it. Scripts saved with 0.4.10 or older carry no mark of which client saved them, so they stay: look through them once in Settings → Scripts, and delete those you do not need. If the phone cannot write the revoke down (storage full), access still ends at once, but the client stays listed and SecondPhone says so and keeps trying: until it is saved, a restart could bring the access back.
- **Protected apps** (Home → Protection & activity, "보호하는 앱"). A protected app is not launched, its screen is not read, captured or touched, and its notifications are neither listed nor answered. SecondPhone itself is always on the list. Since 0.4.6 a new install starts with the payment, bank and securities apps SecondPhone knows; an update keeps the list you already chose. An agent that meets a protected app gets one answer: "금지 앱 목록에 있는 앱입니다. 폰의 SecondPhone → 보호하는 앱에서 뺄 수 있습니다." This list is the only block on which apps an agent may open: `phone_intent`, `phone_open_app` and `phone_open_url` start anything else, including calls, settings, alarms and install screens. Links with `javascript:`, `file:`, `content:`, `intent:`, `android-app:` and `data:` are never opened ("이 주소 형식은 열 수 없습니다").
- **Recent activity** (Home → Protection & activity). Which client did what. It is kept on the phone only and does not record screen content, typed text, notifications, app names or links.
- **Report a problem** (Settings). Opens a public GitHub issue in the browser with text the owner has seen and can edit; nothing is sent by the app. The app fills in its version, the phone model, the Android version and names from fixed lists, never an address, a code, a client's name, an app or screen text ([details](control.md#report-a-problem)).
- **Control indicator** (Home → Protection & activity). A border, label and cursor on screen while an agent is in control.
- **Scripts** (Settings → Scripts). Agents with control save, run and delete scripts without asking. Built-in recipes come with the app. You can switch any script or recipe off; it then answers `script_disabled`, and your choice survives updates.
- **Passwords and the clipboard.** An agent with control can type into password fields and read the clipboard, a copied password too. Those values go only to the agent that asked: they are never written to Recent activity, the phone's journal or its log, and a typed password is not read back (`value_masked`).

## The phone's identity

The phone's address comes from a key in the app's private storage. Uninstalling SecondPhone or clearing its data deletes the key. The phone then gets a new address, and every client has to be paired again. The setup command never does either.

## Updates and the setup command

- `secondphone setup` downloads the APK and `SHA256SUMS.txt` from this repository's GitHub release, and installs the APK only if its SHA-256 matches and the APK is signed with the SecondPhone release certificate. The checksum alone would only prove the file matches its own release page. The signer check runs on the computer before `adb install` and before any permission is granted: it verifies the APK signature (schemes v2, v3 and v3.1), that the contents match it, that there is exactly one signer, and that the certificate's SHA-256 is `e87b2d11d37119353118ec86b1f15b22dd37236969fa548594af20812290c923`, the same value the app pins for its own updates. With `--apk`, it checks a `SHA256SUMS.txt` next to the local file if there is one, and applies the same signer check, so an APK you signed yourself is refused.
- Releases are built and signed only by GitHub Actions, from a version tag, with the key held in a protected environment; each carries `SHA256SUMS.txt` and GitHub build provenance. See [distribution.md](distribution.md).
- With **Updates** on **Automatic** or **Tell me** (Settings → Updates; off in a fresh install, `setup` turns on Automatic), the app checks GitHub once a day for a newer release. GitHub sees the phone's IP address. An update installs only if it is signed with the same certificate as the installed app and the maintainer's approval names its exact bytes ([updates.md](updates.md)).
- **Let agents update SecondPhone** (Settings → Updates) decides whether a client with control may start an update. It can only install the latest official release.

## What SecondPhone does not protect against

- **A client you approved.** An approved client with control can do what you could do by hand in any app that is not protected. We recommend a spare or dedicated phone, signed in only to accounts you would hand to that assistant; which phone you use is your choice. See [Know the risks](../README.md#know-the-risks) in the README.
- **Prompt injection.** Text on the phone's screen or in a notification can try to instruct the assistant that reads it.
- **Terms of service.** Automating apps such as Instagram or KakaoTalk may break their terms.
- **Risks the owner accepted (2026-12-21).** KakaoTalk recipes have no rate limit of their own: an AI allowed to use them can send as often as it calls them. A main phone (mp1) behind the hub takes full control from the hub at any time by default, with no approval per call and the hour window off; whoever controls the hub's AI controls that phone. `--read-only` and **Hub calls: 1 hour after opening** narrow it.

## Reporting a vulnerability

Do not open a public issue. Open a [private security advisory](https://github.com/sweetheart-dev/secondphone/security/advisories/new) on GitHub.

Include the SecondPhone version (Settings, at the bottom), the Android version and device model, steps to reproduce, and what an attacker can read or do and what access they need first. Before attaching logs or screenshots, remove pairing codes, tokens, your phone's hostname, webhook URLs and private notification content.
