# KakaoTalk recipes

> **Status: not ready to use.** Both scripts ship with `verified: false` and return `recipe_unverified` without touching the phone. The KakaoTalk selectors in the `UI` block (Chats tab, room title, message field, send button) have not been checked on a real phone yet, and there is no measured timing. The room-matching logic is covered by mock tests in `test/recipes.test.js`.

| Saved name | File | Arguments | What it does |
|---|---|---|---|
| `kakao_send` | [`send.js`](send.js) | `room`, `text` (1 to 2000 characters), `self` (optional) | Sends one message to the chat room named exactly `room` |
| `kakao_read` | [`read.js`](read.js) | `room`, `n` (1 to 50), `self` (optional) | Returns the last `n` messages on screen in the chat room named exactly `room` |

Pass `"self": true` to accept only the chat with yourself. Then a group chat or a friend with the same name can never be picked.

## How a room is chosen

Both recipes refuse to guess.

1. From KakaoTalk's main screen the script opens search, types the name and switches to the **채팅방** (chat rooms) tab.
2. It keeps the result rows that start with the name. A row reads "name, last message, time" without separators, so `Team` and `Team A` both start with `Team`.
3. It opens each kept row (three at most), reads the room title back, and leaves again. Only a title that equals the name exactly counts.
4. Exactly one exact title: that room is opened once more, its title is read again, and the script continues. Two or more: `ambiguous_room`, with each candidate's position in the results, and nothing is sent. None: `room_not_found`.

With `self: true` there is a shortcut: on the chats tab the row of the chat with yourself is marked (its description starts with `나, <name>,`). If exactly one row on screen reads like that, the script opens it directly and reads the title back; if the title is not the name, or no such row is on screen, it falls back to the search above.

Limits that stop the script instead of guessing:

- **Results that need scrolling** return `search_results_incomplete`: a same-named room could be off screen. This does not apply with `self: true`, because there is only one chat with yourself.
- **More than three look-alike rows** return `too_many_candidates`.
- Right before the send tap, `kakao_send` reads the room title one more time.
- Backing out stops as soon as KakaoTalk is no longer the app in front.

## Results

The common codes are in [the recipes README](../README.md#result-codes). These are specific to KakaoTalk:

| `status` | Meaning | Sent? |
|---|---|---|
| `sent` | The send button was tapped once. `confirmed: true` means the message then appeared in the room; `false` means it was not seen within 2 seconds. `self_chat` says whether the room is the chat with yourself | Yes, or possibly |
| `read` | `messages` holds the rows read, `pending_notifications` the count of that room's held notifications | No |
| `ambiguous_room` | Several rooms have this name. See `candidates` | No |
| `search_results_incomplete`, `too_many_candidates` | Too many rooms match to prove the name unique | No |
| `room_not_found` | No room has exactly this name | No |
| `chat_list_not_found`, `search_unavailable`, `search_changed`, `room_did_not_open`, `wrong_room` | The script stopped before sending. Only `wrong_room` from the last check can leave a typed draft in the field | No |
| `draft_mismatch`, `send_button_not_found` | The text was typed but not sent. The draft is left in the field | No |

## Privacy

- `kakao_read` returns only the requested room's messages. `pending_notifications` is a count taken from notifications the phone already holds, before the room is opened.
- Candidates for an ambiguous name carry the name and result position only, never message text. Look-alike rooms are opened only to read their title; opening a room marks it as read.
- The name you search for may be kept in KakaoTalk's recent searches on the phone.
- Opening a room in KakaoTalk marks its messages as read. `kakao_read` cannot avoid that.
- Room names and message text are arguments. None are stored in the scripts.
