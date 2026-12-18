# KakaoTalk recipes

**Disabled by default.** During development on 2026-12-18, an account received an Open Chat usage restriction after repeated automated use. The records include up to 83 read attempts in about 40 minutes and 20 confirmed self-chat sends during the day. We have not established the cause. See [Know the risks](../../README.md#know-the-risks).

The earlier marked self-chat path was live-tested on KakaoTalk 26.11.0 (Korean interface), Galaxy S24+ SM-S926N, Android 17. The current restricted revision was checked with mocks only. It adds a second self-marker check, removes every search and scrolling path, and requires the app's audit guard. No new live KakaoTalk test was performed. The earlier measurements are in [the benchmark history](../../docs/benchmarks.md).

| Saved name | File | Required arguments | What it does |
|---|---|---|---|
| `kakao_send` | [`send.js`](send.js) | `room`, `text`, `self: true` | Attempts one message to the exact marked chat with yourself |
| `kakao_read` | [`read.js`](read.js) | `room`, `n` (1–50), `self: true` | Reads the last visible messages in the exact marked chat with yourself; opening a room marks it read |

The owner must expressly enable KakaoTalk recipes in SecondPhone after reading the risk notice. Approval of the saved script alone is insufficient. The phone allows at most one KakaoTalk recipe attempt in a rolling 60 seconds and five in a rolling ten minutes, across reading, opening and sending. Refused attempts do not touch KakaoTalk.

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

The current revision has no new speed measurement. Earlier live timings do not predict current behavior. If an account receives a restriction notice, stop automating KakaoTalk and follow the app's own support guidance.
