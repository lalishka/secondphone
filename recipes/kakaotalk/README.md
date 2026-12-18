# KakaoTalk recipes

> **Status: checked on one phone.** KakaoTalk 26.11.0 with the Korean interface, on a Galaxy S24+ (SM-S926N) with Android 17, on 2026-12-18. The scripts find the screen by KakaoTalk's Korean labels and internal ids, so another language or a KakaoTalk update can break them; they then stop with a status such as `search_unavailable` instead of guessing. Timing and its limits are in [`docs/benchmarks.md`](../../docs/benchmarks.md).

| Saved name | File | Arguments | What it does |
|---|---|---|---|
| `kakao_send` | [`send.js`](send.js) | `room`, `text` (1 to 2000 characters), `self` (optional) | Sends one message to the chat room named exactly `room` |
| `kakao_read` | [`read.js`](read.js) | `room`, `n` (1 to 50), `self` (optional) | Returns the last `n` messages on screen in the chat room named exactly `room` |

Pass `"self": true` to accept only the chat with yourself. Then a group chat or a friend with the same name can never be picked.

## How a room is chosen

Both recipes refuse to guess.

1. From KakaoTalk's main screen the script opens search, types the name and switches to the **채팅방** (chat rooms) tab.
2. It keeps the result rows that start with the name. A row reads "name, last message, time" without separators, so `Team` and `Team A` both start with `Team` and cannot be told apart from the list.
3. Exactly one such row: the script opens it and reads the room title back. Only a title that equals the name exactly counts; otherwise it leaves and returns `room_not_found`.
4. Two or more rows: `ambiguous_room`, with each row's position and whether it is the chat with yourself. No room is opened, because opening a room marks it as read. Ask for a more exact name.

With `self: true` there is a shortcut: on the chats tab the row of the chat with yourself is marked (its description starts with `나, <name>,`). If exactly one row on screen reads like that, the script opens it directly and reads the title back; if the title is not the name, or no such row is on screen, it falls back to the search above.

Limits that stop the script instead of guessing:

- **Results that need scrolling** return `search_results_incomplete`: a same-named room could be off screen. This does not apply with `self: true`, because there is only one chat with yourself.
- Right before the send tap, `kakao_send` reads the room title one more time.
- Backing out stops as soon as KakaoTalk is no longer the app in front.

## Results

The common codes are in [the recipes README](../README.md#result-codes). These are specific to KakaoTalk:

| `status` | Meaning | Sent? |
|---|---|---|
| `sent` | The send button was tapped once. `confirmed: true` means the message then appeared in the room; `false` means it was not seen within 5 seconds (it may still appear later; check with `kakao_read` and never resend blindly). `self_chat` says whether the room is the chat with yourself | Yes, or possibly |
| `read` | `messages` holds the rows read, `pending_notifications` the count of that room's held notifications | No |
| `ambiguous_room` | Several result rows start with this name. `candidates` gives each row's position and whether it is the chat with yourself | No |
| `search_results_incomplete` | The results need scrolling, so the name cannot be proven unique | No |
| `room_not_found` | No room has exactly this name | No |
| `chat_list_not_found`, `search_unavailable`, `room_did_not_open`, `wrong_room` | The script stopped before sending. Only `wrong_room` from the last check can leave a typed draft in the field | No |
| `draft_mismatch`, `send_button_not_found` | The text was typed but not sent. The draft is left in the field | No |

## Privacy

- `kakao_read` returns only the requested room's messages. `pending_notifications` is a count taken from notifications the phone already holds, before the room is opened.
- Candidates for an ambiguous name carry the name and result position only, never message text. Only the single matching row is ever opened. With `self: true` a row that looks like the marked chat with yourself may be opened to read its title; opening a room marks it as read.
- The name you search for may be kept in KakaoTalk's recent searches on the phone.
- Opening a room in KakaoTalk marks its messages as read. `kakao_read` cannot avoid that.
- Room names and message text are arguments. None are stored in the scripts.
