# KakaoTalk recipe

`kakao_share_send` is built into SecondPhone 0.4.6 and newer. An AI calls `phone_recipe_run` with `{"name": "kakao_share_send", "args": {"to": "...", "text": "..."}}`; nothing is saved or approved. It is on by default and sends from your own account; to stop it, switch it off in SecondPhone (Settings → Scripts). Your choice survives updates.

It was run on KakaoTalk 26.11.0 (Korean interface), Galaxy S24+ SM-S926N, Android 17: to yourself and to one friend (2026-12-22). v1 once sent a share sheet left open with an older text; v2 sends only from a new share screen (`share_screen_not_fresh` otherwise). The earlier `kakao_send` and `kakao_read` recipes were withdrawn in 0.4.6, and an update removes their saved copies. To read or write in a chat room, the AI can open KakaoTalk itself with the ordinary tools.

| Name | File | Required arguments | What it does |
|---|---|---|---|
| `kakao_share_send` | [`share.js`](share.js) | `to`, `text` | Shares one message through KakaoTalk's share screen to one exactly named friend or chat, or to yourself with `to: "나에게"` |

Only fixed stage names, timestamps and recipient category are recorded in the app's recipe audit. Names, message text and argument values are not logged. If a send result is unclear, do not send again: look at the chat first.

## Sharing (`kakao_share_send`)

The recipe starts KakaoTalk's own share screen with `intent()` (SecondPhone 0.4.1 or later), so no chat is opened to type in. It types `to` into the share screen's search and takes a friend row whose whole label is `to`; with no such friend, one chat of exactly that name. Two or more friends of that name, or several chats and no friend, stop with `recipient_not_unique` and nothing is chosen. After the tap it checks that exactly one recipient is chosen, that it is `to`, and that the button reads "1 보내기". Only then does it tap that button, once. `to: "나에게"` uses the share screen's own button for yourself. However it ends, the recipe closes the share screen and then goes Home, so no search or text is left in KakaoTalk. It presses Back only while the share sheet itself is on screen, in the new task the share opened, so it cannot land in a chat. If the run is cut off (time limit, cancelled request), SecondPhone closes the sheet; after Pause or Revoke nothing more is pressed, so it stays open.

If the result is unclear, do not send again: look at the chat first.

| Status | Meaning |
|---|---|
| `share_screen_not_found` | The share screen did not come up; nothing was chosen |
| `recipient_not_found`, `recipient_not_unique` | No single exact recipient (a friend whose row also shows the name with a status counts too); group, team and open chats are never picked; nothing was chosen. When the room is not in the share list, the result hints that the AI can open KakaoTalk and search |
| `selection_mismatch` | The chosen recipient or the button did not read back as asked; nothing was sent |
| `sent` | One send tap, and the share screen closed |
| `unknown` | The send tap ran but the share screen did not close within five seconds, or the second tap for yourself failed partway; do not send again before looking |
