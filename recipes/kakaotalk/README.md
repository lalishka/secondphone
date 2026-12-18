# KakaoTalk recipes

> **Status: not ready to use.** Both scripts ship with `verified: false` and return `recipe_unverified` without touching the phone. The KakaoTalk selectors in the `UI` block (Chats tab, room title, message field, send button) have not been checked on a real phone yet, and there is no measured timing. The room-matching logic is covered by mock tests in `test/recipes.test.js`.

| Saved name | File | Arguments | What it does |
|---|---|---|---|
| `kakao_send` | [`send.js`](send.js) | `room`, `text` (1 to 2000 characters) | Sends one message to the chat room named exactly `room` |
| `kakao_read` | [`read.js`](read.js) | `room`, `n` (1 to 50) | Returns the last `n` messages on screen in the chat room named exactly `room` |

## How a room is chosen

Both recipes refuse to guess.

- The name must match a chat room's name **exactly**. `Team` does not match `Team A`.
- The whole chat list is read first. If two rooms share the name, the result is `ambiguous_room` with each candidate's position in the list, and nothing is opened or sent. Rename one room, then run again.
- If the list is too long to read to its end, the result is `chat_list_not_fully_read`: the name cannot be proven unique.
- After the room opens, its title is read back. If it is not the requested name, the script goes back and returns `wrong_room`.

## Results

The common codes are in [the recipes README](../README.md#result-codes). These are specific to KakaoTalk:

| `status` | Meaning | Sent? |
|---|---|---|
| `sent` | The send button was tapped once. `confirmed: true` means the message then appeared in the room; `false` means it was not seen within 2 seconds | Yes, or possibly |
| `read` | `messages` holds the rows read, `pending_notifications` the count of that room's held notifications | No |
| `ambiguous_room` | Several rooms have this name. See `candidates` | No |
| `ambiguous_on_screen` | The name also appears elsewhere on screen (for example as another room's last message), so the row cannot be told apart | No |
| `room_not_found` | No room has exactly this name | No |
| `chat_list_not_found`, `chat_list_not_fully_read`, `room_did_not_open`, `wrong_room` | The script stopped before typing | No |
| `draft_mismatch`, `send_button_not_found` | The text was typed but not sent. The draft is left in the field | No |

## Privacy

- `kakao_read` returns only the requested room's messages. `pending_notifications` is a count taken from notifications the phone already holds, before the room is opened.
- Candidates for an ambiguous name carry the name and list position only, never message text.
- Opening a room in KakaoTalk marks its messages as read. `kakao_read` cannot avoid that.
- Room names and message text are arguments. None are stored in the scripts.
