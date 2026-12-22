# KakaoTalk recipes

The sending recipes (`kakao_send`, `kakao_share_send`) are **on as soon as an AI saves them**: no approval page and no switch on the phone. They send from your own account; to stop them, switch them off in SecondPhone (Settings → Scripts). `kakao_read` stays off until the owner turns it on.

The earlier marked self-chat path was live-tested on KakaoTalk 26.11.0 (Korean interface), Galaxy S24+ SM-S926N, Android 17. The current restricted revision was checked with mocks only. It adds a second self-marker check, removes every search and scrolling path, and requires the app's audit guard. No new live KakaoTalk test was performed. `kakao_share_send` v1 once sent a share sheet left open with an older text (2026-12-22); v2 sends only from a new share screen (`share_screen_not_fresh` otherwise) and needs SecondPhone 0.4.5 or later. The earlier measurements are in [the benchmark history](../../docs/benchmarks.md).

| Saved name | File | Required arguments | What it does |
|---|---|---|---|
| `kakao_send` | [`send.js`](send.js) | `room`, `text`, `self: true` | Attempts one message to the exact marked chat with yourself |
| `kakao_read` | [`read.js`](read.js) | `room`, `n` (1–50), `self: true` | Reads the last visible messages in the exact marked chat with yourself; opening a room marks it read |
| `kakao_share_send` | [`share.js`](share.js) | `to`, `text` | Shares one message through KakaoTalk's share screen to one exactly named friend or chat, or to yourself with `to: "나에게"` |

To install one, an AI saves the file's exact code under its own name with `phone_scripts` (`save`), under any scripting policy but **Off**. A sending recipe is saved approved and switched on; if the owner switched it off before, saving it again keeps it off. `kakao_read` asks the owner at the `approval_url`, starts off, and the owner turns it on in the app after a warning. Code that differs from the release, or the same code under another name, is refused (`recipe_unverified`). If a send result is unclear, do not send again: look at the chat first.

## Room selection and privacy

The recipes only inspect the main Chats tab for a visible self-chat row. They require both the separate self label in folded accessibility text and a matching marked row description, then check the exact title after opening. If a row is missing, ambiguous, unmarked, or the app's layout changes, they stop. They do not search, scroll, open general or Open Chat rooms, or fall back to other automation. An ordinary room could otherwise imitate a row description, so the double check is intentional.

Only fixed stage names, timestamps and room category are recorded in the app's recipe audit. Names, message text and argument values are not logged. The read result returns requested messages and a count of matching held notifications; use read only when authorized by the owner. No recipe retries an uncertain send.

| Status | Meaning |
|---|---|
| `self_chat_required` | The request did not explicitly set `self: true`; nothing is opened |
| `self_chat_not_visible` | No uniquely marked row was visible on the Chats tab; nothing is opened |
| `recipe_requires_update` | The trusted recipe audit guard is unavailable; nothing is opened |
| `chat_list_not_found`, `room_not_found`, `room_did_not_open` | The required screen or title could not be confirmed; no text is typed |
| `draft_mismatch`, `wrong_room`, `send_button_not_found` | No send tap was issued; a draft may remain |
| `sent` | One send tap; `confirmed: true` means a new bubble was observed; `false` means it was not observed within five seconds |
| `read` | The visible messages and notification count were returned |

The current revision has no new speed measurement. Earlier live timings do not predict current behavior.

## Sharing (`kakao_share_send`)

The recipe starts KakaoTalk's own share screen with `intent()` (SecondPhone 0.4.1 or later), so no chat is opened to type in. It types `to` into the share screen's search and takes a friend row whose whole label is `to`; with no such friend, one chat of exactly that name. Two or more friends of that name, or several chats and no friend, stop with `recipient_not_unique` and nothing is chosen. After the tap it checks that exactly one recipient is chosen, that it is `to`, and that the button reads "1 보내기". Only then does it tap that button, once. `to: "나에게"` uses the share screen's own button for yourself. The recipe leaves with Home, never Back, because Back can land in whichever chat was open before.

If the result is unclear, do not send again: look at the chat first.

| Status | Meaning |
|---|---|
| `share_screen_not_found` | The share screen did not come up; nothing was chosen |
| `recipient_not_found`, `recipient_not_unique` | No single exact recipient (a friend whose row also shows the name with a status counts too); group, team and open chats are never picked; nothing was chosen |
| `selection_mismatch` | The chosen recipient or the button did not read back as asked; nothing was sent |
| `sent` | One send tap, and the share screen closed |
| `unknown` | The send tap ran but the share screen did not close within five seconds, or the second tap for yourself failed partway; do not send again before looking |
