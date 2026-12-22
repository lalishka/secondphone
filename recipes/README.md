# Recipes

A recipe is a saved script: one `phone_run_script` call does a whole task on the phone, instead of an AI tapping step by step.

| Folder | Recipes |
|---|---|
| [`instagram/`](instagram/README.md) | `ig_schedule_carousel` (Mac runner, dry run by default) |
| [`kakaotalk/`](kakaotalk/README.md) | `kakao_send`, `kakao_read`, `kakao_share_send` |
| [`system/`](system/README.md) | `notification_summary` |
| [`_template/`](_template/README.md) | Starting point for a new recipe |

Each folder has a `manifest.json` that lists its recipes: the saved name, the arguments, and whether the recipe was verified on a real phone. `secondphone recipes install` builds its list from those files.

## Install

Nothing is installed for you. To add a recipe to your phone:

1. Read the script. It is short, and it is what will run on your phone.
2. Ask your AI to save it: `phone_scripts` with `action: "save"`, the `name` from the manifest (for example `kakao_send`) and the file's contents as `code`. Depending on the policy under Settings → **Scripts**, the phone shows you an approval link first.
3. Run it: `phone_run_script` with that `name` and `args`, for example, the read-only `notification_summary` with `{}`. The KakaoTalk sending recipes are on once saved (the owner can switch them off in the app); `kakao_read` stays off until the owner turns it on. `kakao_send` and `kakao_read` require `self: true`.

`secondphone recipes install` prints these steps as a prompt you can paste into an AI. It does not save or run anything. A recipe marked "not verified on a real phone" returns `recipe_unverified` or has only been run against a mock; treat it as a draft.

## Result codes

Every recipe returns an object with a `status`. These codes mean the same everywhere:

| `status` | Meaning |
|---|---|
| `invalid_args` | An argument is missing or malformed. Nothing touched the phone |
| `recipe_unverified` | The script's selectors were never checked on a real phone, so it did nothing |
| `ok`, `sent`, `read`, `done` | The task ran. Read the recipe's own README for what each one promises |
| anything else | The recipe stopped on purpose and says why. Recipes that can send carry `sent: false` whenever nothing went out |

If the script run itself ends with `outcome: "unknown"`, an input may or may not have reached the phone. **Do not run the recipe again** until you have looked at the screen. No recipe here retries a send.

## Adding a recipe

Copy [`_template/`](_template/README.md). A recipe is accepted when all of this holds:

1. **One exact target.** It acts only when exactly one thing matches the argument exactly. Several matches return candidates and do nothing; no match returns a `..._not_found` code.
2. **Read back before acting.** After navigating, it checks that the screen is the one asked for, and backs out if not.
3. **One send, no retry.** A tap that sends, pays, posts or deletes happens at most once. An uncertain outcome is reported, never repeated.
4. **Mock tests.** `npm test` covers the unique, ambiguous, wrong-target and invalid-argument paths, and shows that the unverified script does nothing.
5. **No private data.** No names, numbers, room titles or message text in the script, tests or docs. They are arguments.
6. **Honest manifest.** `verified` is `true` only after a run on a real phone, and then `tested_with` (`app_version`, `android`, `device`, `date`) and `timing_ms` (`median`, `n`) are required. The script's own `verified` flag must say the same. Timing is the whole request as an MCP client sees it, measured over at least 5 runs. If a later safety-only revision was mock-tested, disclose that in `verification_note` and distinguish historical timing from current behavior.
7. **Runtime limits.** Synchronous ES5, under 32 KiB, no more than 30 inputs. See `app/tsfunnel/guides/script-api.md`.
