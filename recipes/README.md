# Recipes

A recipe is a saved script: one `phone_run_script` call does a whole task on the phone, instead of an AI tapping step by step.

| Recipe | Arguments | What it does |
|---|---|---|
| [`kakao_send`](kakao_send.js) | `room`, `text` | Sends one KakaoTalk message to the chat room named exactly `room` |
| [`kakao_read`](kakao_read.js) | `room`, `n` (1 to 50) | Returns the last `n` messages on screen in the chat room named exactly `room` |
| [`notification_summary`](notification_summary.js) | `package` (optional), `limit` (1 to 50, optional) | Counts held notifications by app and conversation title. Read-only |

> **Status: the two KakaoTalk recipes are not ready to use.** They ship with `verified: false` and return `recipe_unverified` without touching the phone. The KakaoTalk selectors in the `UI` block (tab, room title, message field, send button) have not been checked on a real phone yet. The room-matching logic is covered by mock tests in `test/recipes.test.js`. There is no measured timing yet. `notification_summary` uses no screen selectors and is not gated, but it has only been run against a mock so far.

## Install

Nothing is installed for you. To add a recipe to your phone:

1. Read the script. It is short, and it is what will run on your phone.
2. Ask your AI to save it: `phone_scripts` with `action: "save"`, `name: "kakao_send"` and the file's contents as `code`. Depending on the policy under Settings → **Scripts**, the phone shows you an approval link first.
3. Run it: `phone_run_script` with `name: "kakao_send"` and `args: {"room": "Family", "text": "On my way"}`.

`secondphone recipes install` prints these steps as a prompt you can paste into an AI. It does not save or run anything.

## How a room is chosen

Both recipes refuse to guess.

- The name must match a chat room's name **exactly**. `Team` does not match `Team A`.
- The whole chat list is read first. If two rooms share the name, the result is `ambiguous_room` with each candidate's position in the list, and nothing is opened or sent. Rename one room, then run again.
- If the list is too long to read to its end, the result is `chat_list_not_fully_read`: the name cannot be proven unique.
- After the room opens, its title is read back. If it is not the requested name, the script goes back and returns `wrong_room`.

## Results

| `status` | Meaning | Sent? |
|---|---|---|
| `sent` | The send button was tapped once. `confirmed: true` means the message then appeared in the room; `false` means it was not seen within 2 seconds | Yes, or possibly |
| `read` | `messages` holds the rows read (`kakao_read`) | No |
| `ambiguous_room` | Several rooms have this name. See `candidates` | No |
| `ambiguous_on_screen` | The name also appears elsewhere on screen (for example as another room's last message), so the row cannot be told apart | No |
| `room_not_found` | No room has exactly this name | No |
| `chat_list_not_found`, `chat_list_not_fully_read`, `room_did_not_open`, `wrong_room` | The script stopped before typing | No |
| `draft_mismatch` | The message field did not hold the exact text. The draft is left in the field | No |
| `send_button_not_found` | The draft is left in the field | No |
| `invalid_args` | Missing or malformed arguments | No |
| `recipe_unverified` | The script has not been enabled (see Status) | No |

If the script run itself ends with `outcome: "unknown"`, the message may or may not have gone out. **Do not run it again** until you have looked at the chat. The recipe never taps send twice and never retries.

## Privacy

- `kakao_read` returns only the requested room's messages. `pending_notifications` is a count of that room's notifications, taken from what the phone already holds before the room is opened.
- Candidates for an ambiguous name carry the name and list position only, never message text.
- Opening a room in KakaoTalk marks its messages as read. `kakao_read` cannot avoid that.
- `notification_summary` returns app, conversation title, counts and times. It never returns message text or reply keys, and it opens nothing, so nothing is marked as read.
- Room names and message text are arguments. None are stored in the scripts.
