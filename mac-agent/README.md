# Mac agent for Muse and Orca

This opt-in MCP connector sends messages from an approved client to Muse through a signed-in Aside profile on the Mac. Muse may act on a message with the full permissions of that account. Only pair clients you trust. The sender label comes from OAuth registration and does not authenticate a human.

## Install on macOS

Use a SecondPhone relay with a control host of `relay.<domain>`. The agent makes an outbound connection. The Mac keeps the device key and terminates TLS. Sign into Muse in the intended Aside profile and use the Korean interface. The adapter uses Korean accessibility labels and stops if it cannot confirm an empty new chat.

From this directory, run the following checks and build the agent.

```sh
go vet ./...
go test -race -count=1 ./...
node --test muse.test.js
umask 077
dir="$HOME/Library/Application Support/SecondPhoneMac"
mkdir -p "$dir" "$HOME/Library/Logs" "$HOME/Library/LaunchAgents"
CGO_ENABLED=0 go build -trimpath -o "$dir/mac-agent" .
```

1. Copy `launchagent.plist` to `~/Library/LaunchAgents/dev.sweetheart.secondphone-mac.plist`. Edit the copy with the full binary path, parent domain, Aside account and profile (`u0:<profile-id>`), full path from `command -v aside`, and both log paths. Use absolute paths throughout. Launchd does not expand `~`. Keep the local copy private.
2. Set both output paths to the same file under your Library/Logs directory, for example `secondphone-mac.log`. Use the commands below to load the job. Launchd starts it again at login.
3. Look for the connector URL and `relay online` in the log. Allow time for certificate issuance on the first HTTPS connection. Check `/health` for HTTP 200 and unauthenticated `/mcp` for 401.

```sh
plist="$HOME/Library/LaunchAgents/dev.sweetheart.secondphone-mac.plist"
chmod 600 "$plist"
plutil -lint "$plist"
launchctl bootstrap "gui/$(id -u)" "$plist"
launchctl print "gui/$(id -u)/dev.sweetheart.secondphone-mac"
```

## Pair and test

1. Add a custom MCP server in the client's plugin directory with the HTTPS URL ending in `/mcp`. Choose OAuth with dynamic client registration. The server supports S256 PKCE.
2. Check the client and return host on **Connect to this Mac**. Enter the six digits from the Mac dialog within ten minutes. Leave **Read only** unchecked to use `send`. The dialog appears once per code. Ignore unexpected requests.
3. Ask the client to call `send("muse", "테스트입니다. 받았음 이라고만 답해 주세요")` once. The response includes a delivery ID, `전달됨` and a JSON line with `delivery_id`, `task_id` and `thread` once the thread exists. Call `read_reply()` every few seconds while it says `pending`. Expect `받았음`. Both `read_reply()` and `read_reply(to="muse")` check your latest delivery. Use `read_reply(id)` when multiple jobs overlap. Send a second test message without other arguments and confirm that it reports `"thread":"continued"` and appears in the same Muse chat.

## Optional Orca destination

Enable this only if the approved clients should also be allowed to start work as the owner in Orca. Existing write grants will apply to both destinations. Configure the bot named `오루나` and a local Orca workspace first. Add the following to the local LaunchAgent's ProgramArguments array before loading it, using absolute paths.

```xml
<string>-orca</string><string>/absolute/path/to/orca</string>
<string>-orca-workspace</string><string>/absolute/path/to/existing/workspace</string>
```

Reload the LaunchAgent and refresh the connector's tools in ChatGPT plugin settings. Try `send(to="오루나", text="테스트입니다. 받았음 이라고만 답해 주세요")`, then `read_reply(to="오루나")` while pending. A read with only a delivery ID works for either bot. Without parameters it still checks Muse.

The first send opens a persistent **Dot · 오루나** terminal tab in Orca. Leave it running. The agent sends the message through a user-private Unix socket. The terminal bridge posts one handoff to the fixed bot via stdin. Only a reply matching the original pane, bot session and message ID is returned. The agent reads the latest matching answer among the last 200 messages in that pane. A later poll can pick up a follow-up answer. If the pane closes, a subsequent send can reopen it. Close it when upgrading the bridge or disabling the integration.

## Operation

- A client's first Muse delivery opens a new Muse chat and becomes a task. Later sends continue the client's latest task in that same chat (`thread=continue`, the default), or the task named by `task_id`. `thread=new` starts another chat and is meant only for when the user asks for a new conversation. A task lasts seven days from its first message.
- To continue, the adapter opens the saved chat URL and types only after that exact address has shown its own messages and stayed idle for three seconds. Otherwise nothing is sent and the tool returns a reason: `thread_unavailable` (deleted chat, login page, or a redirect to the main chat), `thread_mismatch` (another chat opened), `busy` (Muse is still answering or the input is missing), `not_owner` or `unknown_task`. It never falls back to a new chat. A failure after Enter is reported as `delivery_failed` because the outcome is uncertain.
- Muse browser operations and the shared active conversation registry use the same atomic mkdir lock, `~/.local/state/orca-tools/phone-desk/muse.lock`. The lock covers one browser operation and its registry update. It is released while Muse generates a reply. Only the lock owner may remove it. A busy lock is never cleared automatically.
- The shared `~/.local/state/orca-tools/phone-desk/muse-active.json` registry is a JSON array, created with private permissions and replaced atomically by rename. Each entry has `url`, `owner` (the agent uses `"mac-agent"`), `task_id`, `delivery_id`, `since` and `until` (UTC RFC 3339 timestamps). It contains no prompt or reply text. Every participant must hold `muse.lock` when reading, checking a URL, or changing the registry, and must preserve other owners' entries. The agent publishes the URL as soon as a send succeeds, keeps a saved conversation listed when it observes generation in progress, and removes its matching delivery after a confirmed answer. An existing entry from another owner blocks continuation with `busy: 다른 창구가 이 대화를 쓰는 중`, even if its check time has passed.
- `until` is a check time, initially 15 minutes after `since`. The agent checks its own overdue entries about once a minute, one conversation at a time under the shared lock. The same read-only Muse adapter verifies the correct URL, no stop button, and a stable answer. It does not download attachments during this check. A confirmed answer removes the entry. Pending or unavailable replies postpone the check by 15 minutes. Other owners perform their own checks.
- The same text sent to the same task within ten minutes is not typed again. The tool returns the earlier delivery ID with `duplicate: true`. A continued send also returns `last_reply_excerpt`, up to 200 characters of the previous answer in that chat, so the client can see that an action was already done. The agent does not judge that itself. A read of a continued delivery ignores answers and attachments that were in the chat before it.
- The adapter sends the client label and text via stdin, records the chat URL, and closes its tab without waiting for Muse to answer. If Muse is still working, later polls reopen that exact thread in a background tab and return `pending` immediately. Reading a thread never types into it. The tool returns the last stable text reply. ChatGPT appears as Dot. Other destinations return `not_supported_yet`.
- For a finished reply the agent uses the Muse save menu for up to four attachments (32 MiB total, MP4, PNG, JPEG, GIF and WebP). It saves them under `~/Downloads/secondphone/` and returns read-only links valid for 24 hours. Anyone with a link can read that one file while the Mac is online. Keep links private. Images up to a combined 4 MiB are also sent as MCP image content. Link expiry leaves local files intact. If macOS asks, grant the agent access to Downloads.
- Each approved client may send to each bot three times per minute and 30 times per hour, up to 4,000 characters each. Two chats can run at once. Limits and reply text are in memory. A private `threads.json` index links each delivery ID to its client, destination and Muse URL or Orca message reference, with timing, length, sender and an optional digest of an in-progress reply. Once saved, these links survive restarts. A private `tasks.json` links each task ID to its client, chat URL, creation time, last delivery and a salted digest of the last message. Neither file holds message or reply text. Only the originating client can read a result for up to one hour. Expired links are ignored and dropped on the next index write. Replies are filtered for credential patterns and capped at 16,000 bytes.
- The agent log includes timestamps, delivery IDs, sender, recipient, character count and outcome. Muse retains the chat in the signed-in account. Device keys, certificates and OAuth state stay under the private application directory. Losing `device.key` changes the address.
- The Mac must be awake. The relay closes disconnected tunnels before HTTP. It cannot serve an offline message under the device name without terminating TLS. The tool descriptions ask clients to say "기기 오프라인" on connection failure. A client may show a connection error instead. There is no offline queue or automatic resend. If the result is uncertain, check Muse before repeating an action.
- Stop the job with `launchctl bootout "gui/$(id -u)/dev.sweetheart.secondphone-mac"`. To revoke all clients or recover from a pairing lockout, stop the job, move `oauth.json` to a private backup outside the state directory, then bootstrap again and re-pair. Leave `device.key` and `certs/` in place.

The earlier test draft for a file inbox is preserved in `testdata/inbox_test.go`. This build exposes only the two tools `send` and `read_reply`.
