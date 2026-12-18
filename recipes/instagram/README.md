# Schedule an Instagram carousel

`ig_schedule_carousel` prepares one Korean Instagram post from a creator's own profile. The default **dry run stops at the 예약 button**. A successful dry run leaves the composer open for inspection. No cleanup or submission follows automatically.

## Run from a Mac

1. Open the intended profile on the paired phone. Use Korean Instagram, a 1080 × 2340 display and the Asia/Seoul device timezone. Have one visible gallery folder containing just the originals. Keep a matching local directory of 2–7 portrait 4:5 originals, with filenames that sort in the intended order. Use zero padding.
2. Review [recipe.js](recipe.js). With the owner's authorization, use `phone_scripts` with `action: "save"`, `name: "ig_schedule_carousel"` and the exact file contents as `code`. Complete any requested approval. Reuse the saved version for subsequent posts.
3. Use Node 20+ and a Python 3 interpreter with Pillow. Set `PYTHON` if the interpreter is not `python3`. Supply the paired device's `SECONDPHONE_MCP_URL` and a current `SECONDPHONE_TOKEN` from a trusted local client through the process environment. Keep credentials and captions out of shell history, logs and Git.
4. Run once from the repository root with the originals directory and a private JSON file on standard input.

```sh
node recipes/instagram/run.mjs /path/to/cuts < /path/to/request.json
```

Example input with a placeholder caption and future time to replace before use.

```json
{
  "album": "2050-example-03-carousel",
  "count": 7,
  "caption": "Example caption",
  "schedule_at": "2026-12-20T20:50:00+09:00",
  "audio": "GO!",
  "expect_account": "morningssi_cider",
  "dry_run": true
}
```

Only use `dry_run: false` with explicit approval for the specific account, media, caption and time. Confirm each result in Instagram. When discarding a dry run, use Back to the editor, Back again, then **다시 시작** and Back to the profile. Leave other drafts alone. Revoke temporary clients on the phone when finished.

## Why the runner is needed

Instagram exposes the photo creation minute instead of the filename. Several photos may have the same label. The saved script also has a 30-input and 60-second limit. The runner makes bounded `phone_run_script` calls with a 60-second timeout, and one `phone_screenshot` call for the gallery. A lone call normally ends at `match_photos`. Keep the phone idle throughout. Do not supply or replay internal continuation fields.

The first call checks the account twice, scans Scheduled content with overlapping pages, and opens a unique matching album. The Mac compares each visible thumbnail to the local originals in filename order, in memory. Matching requires a unique correlation of at least 0.92 with a margin of 0.08. The next call checks bounds, selection badges, portrait ratio, audio, caption and sharing settings. The runner continues at the date wheels if needed and reads back the exact GMT+09:00 time and enabled scheduling state. Only a footer labelled exactly 예약 may be used for submission. After a schedule tap, the script looks for that time in Scheduled content. Logs contain stage names and timestamps only.

An existing MCP client can import `runCarousel(call, args, photoMatcher(folder, capture))` from [run.mjs](run.mjs). Supply a function returning decoded MCP tool JSON and a capture function returning the same phone's original-size screenshot as a Buffer. Release the screen lease when done.

## Limits and results

- The account defaults to `morningssi_cider`, count to 7 and dry run to true. The caption must round-trip exactly through the field, with 1–499 UTF-16 code units and no surrounding whitespace. The track must be visible with the exact requested title and artist 코르티스.
- Use a future ISO timestamp ending in `+09:00`, at least 15 minutes ahead, with zero seconds and a five-minute increment. Long wheel adjustments, an unreadable list, lists over ten pages, partially visible albums, unexpected languages or layout changes may stop the run.
- The script never adds locations, people or AI labels. It stops on an exposed AI label that cannot be verified off. The tested composer exposed no manual AI switch. Instagram's automatic labels are unchanged. Cross-sharing must already be off.
- The initial call checks the phone's recent input journal. It waits for a 120-second quiet interval by refusing early starts, limiting input-bearing workflows to five per ten minutes. Other phone inputs, including cleanup, also count. The journal resets when the app restarts. Use one client at a time.
- The saved script has no persistent storage. The Mac runner owns continuation state. Never call an internal phase independently or leave another operator in control between phases. The list check and submission are not atomic.

| Status | Meaning |
|---|---|
| `dry_run` | Exact final button reached. Nothing submitted |
| `scheduled` | One schedule tap and the requested slot observed in the list |
| `unconfirmed`, `unknown` | Inspect the phone and list manually. Never automatically retry |
| `invalid_args`, `recipe_unverified`, `rate_limited`, `history_unavailable` | No workflow started |
| `wrong_account`, `wrong_app`, `unsafe_screen`, `duplicate_schedule` | Stopped on an identity, screen or time conflict |
| `album_not_found`, `ambiguous_album`, `wrong_album`, `count_mismatch`, `photo_mismatch`, `invalid_match`, `selection_mismatch` | Album or order could not be verified |
| `audio_not_found`, `ambiguous_audio`, `caption_mismatch`, `metadata_mismatch`, `sharing_enabled`, `ai_label` | Draft could not be verified |
| `schedule_disabled`, `time_mismatch`, `schedule_button_missing`, other stops | Inspect the reported stage. A partial draft may remain |

Run the mocks with `node --test recipes/instagram/recipe.test.js`. The thumbnail test uses the configured Pillow interpreter.

## Device evidence

On 2026-12-18 the saved script reached the enabled 예약 footer on three dry runs with the same seven-image album and time. Each run ended with `sent: false`. Each test composer was discarded separately before returning to the profile. The final schedule tap and post-submit list confirmation have mock coverage only.

| Dry run | Saved script calls (ms) | Mac total (ms) |
|---|---|---|
| 1 | 19,648 / 25,184 / 3,255 | 49,501 |
| 2 | 19,726 / 24,956 / 4,747 | 51,091 |
| 3 | 19,869 / 25,129 / 3,150 | 49,319 |

The median workflow time was **49.5 seconds** including screen capture and matching, excluding setup, quiet intervals and manual discard. The manifest reports the median of nine individual MCP saved-script requests. The first run used a USB screen capture for matching and the next two used the MCP screenshot. The Mac client called the exported runner in all three runs. The command-line credential adapter has mock coverage only.
