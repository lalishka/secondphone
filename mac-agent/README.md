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
<string>-orca</string><string>/Applications/Orca.app/Contents/Resources/bin/orca</string>
<string>-orca-workspace</string><string>/absolute/path/to/existing/workspace</string>
```

Reload the LaunchAgent and refresh the connector's tools in ChatGPT plugin settings. Try `send(to="오루나", text="테스트입니다. 받았음 이라고만 답해 주세요")`, then `read_reply(to="오루나")` while pending. A read with only a delivery ID works for either bot. Without parameters it still checks Muse.

Point `-orca` at the CLI inside Orca.app, not at a wrapper on your `PATH`: launchd starts the agent with only `/usr/bin:/bin:/usr/sbin:/sbin`, and a wrapper that needs a newer interpreter fails there.

No terminal stays open. The agent itself sends from an Orca Run mailbox it owns. Orca keeps that mailbox, and the bot's replies in it, without a live pane. Only creating the mailbox needs a live terminal: on the first start the agent opens a short **SecondPhone 오루나 우편함 만들기** pane, which saves the Run ID to `oruna-mailbox` in the state directory and is closed again. Orca accepts mail from a Run it no longer has and shows its mailbox as empty, so the agent asks `orca orchestration run-show` about its Run once a minute and before each send. If Orca answers `run_not_found` (after a reset or a cleanup), the agent deletes `oruna-mailbox`, logs `oruna mailbox lost`, and makes a new mailbox the same way. Queued messages stay; any already tried from the old mailbox get a new request ID.

- `send(to="오루나")` writes the message to `oruna-outbox.json` (private, in the state directory) and returns a delivery that reads `pending` until Orca takes it. The text is removed from the file once Orca has it; delivered entries are dropped after two hours. At most 50 messages wait.
- A background loop hands queued messages to Orca one at a time. While the Orca runtime is not running it waits 2 s, then doubles up to one minute; with nothing queued it checks once a minute. A queue left by a restart or crash is sent when the agent starts again.
- Every message carries its own `--retry-request` ID. When a send fails after Orca may already have taken it, the retry repeats that ID and Orca replays the first message instead of sending a second one.
- Only a reply matching the Run mailbox, bot session and message ID is returned, the latest among the last 200 messages in the mailbox. A later poll can pick up a follow-up answer.
- The log (`secondphone-mac.log`) records `oruna queued`, `oruna delivered`, `oruna Orca connected` and `oruna Orca disconnected: …`. `mac-agent status` prints one line: connected or not, how many messages wait, the last delivery and the last check. "응답 없음" means the agent has not checked for three minutes.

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
- Stop the job with `launchctl bootout "gui/$(id -u)/dev.sweetheart.secondphone-mac"`. To revoke one client, use `mac-agent owner revoke`. To revoke all clients or recover from a pairing lockout, stop the job, move `oauth.json` to a private backup outside the state directory, then bootstrap again and re-pair. Leave `device.key` and `certs/` in place.

## Owner approval without a person (off by default)

By default every new approval needs the six digits from the Mac dialog. The owner can let the Mac approve by itself with a private policy file, `owner.json`, in the state directory. The file must have mode 600 and must parse exactly. A missing, readable or malformed file, or `"autoApprove": false`, leaves every approval manual. Keep it out of any repository.

```json
{
 "autoApprove": true,
 "reconnect": true,
 "local": true,
 "allow": [{"name": "ChatGPT", "redirectHosts": ["chatgpt.com"]}],
 "refreshDays": 365,
 "refreshGraceMinutes": 60
}
```

- `reconnect` lets a client that already holds an approval authorize again without a code. It keeps the access it had, including read only.
- `allow` approves a client seen for the first time only when it registered through the owner link and its name and redirect host both match one rule. Run `mac-agent owner link -domain <domain>` once and give the printed address, which ends in `/k/<key>/mcp`, to the client in place of the plain `/mcp` address. The key is shown once and only its hash is stored. Add `"readOnly": true` to a rule to approve without tools that write. A client that does not match is held: it sees the normal page and needs the code from the Mac.
- `local` accepts tokens signed with the device key, for processes on this Mac. `mac-agent token -name <label> -ttl 1h` prints one for an `Authorization: Bearer` header. A token lasts at most 30 days. `"localNotBefore": <Unix seconds>` refuses every local token issued earlier.
- `refreshDays` and `refreshGraceMinutes` lengthen the defaults. By default an access token lasts one hour and a refresh token 60 days from its last use, and each refresh replaces the refresh token, with 30 seconds to repeat a refresh whose answer was lost. A client that refreshes stays connected without anyone.

Every approval, hold and revocation is appended to the private `approvals.jsonl` with the time, client ID, name, redirect host and rule. It holds no code, token or key.

```sh
mac-agent owner clients            # registered clients and whether each is approved
mac-agent owner log -n 50          # recent approval records
mac-agent owner revoke <client_id> # remove one client and its tokens
mac-agent owner link -rotate       # replace the owner link
```

`clients` and `revoke` talk to the running agent through `owner.sock` in the state directory. To stop a revoked client from coming back by itself, also remove its rule or rotate the link.

The same policy can cover the owner's phones. Open a pairing window on the phone, then pin this Mac's key there once and send the policy. The phone applies it by itself afterwards, also while the Mac is off.

```sh
mac-agent owner phone-key -phone <phone host>     # reads the six digits from standard input, prints the start of the pin
mac-agent owner phone-policy -phone <phone host>  # signs owner.json for that phone; repeat after each change
```

The phone shows the pinned key under Settings, Owner Mac key, with the same eight characters `phone-key` printed, when it was pinned, and the serial number and expiry of the policy. Remove this key there deletes the key and the policy and leaves connected clients alone. The phone uses `autoApprove`, `reconnect`, `linkHash` and `allow`. A policy sent to a phone expires after `-days` (365 by default, at most 400), so send it again before then. The pin each phone answered with is kept in the private `phones.json`.

What this trusts, and what can be forged:

- The connector host name is public, because its certificate is in the transparency logs. Anyone can register a client and choose its name and redirect address, and anyone with an account on a platform such as ChatGPT can make that platform's real redirect address appear. A name and a redirect host therefore prove nothing, which is why they are never enough without the owner link.
- The owner link key is the secret. Whoever holds it and knows a rule can connect, so give it only to clients you trust, and rotate it if it may have leaked. Rotation ends approval for clients registered under the old key that were not approved yet. Clients already approved keep working.
- With `reconnect`, a client ID acts as a secret shared with that client. It is random, never listed publicly, and appears in the address bar while that client authorizes. Someone who learns it can obtain that client's access, so revoke a client whose ID may have leaked.
- A local token is as strong as the device key file. Any process running as the owner can read it, and such a process could already use the Mac as the owner.
- An approved client can send to Muse and Orca as the owner. Payments and password entry remain the owner's, and no approval here changes that.

The earlier test draft for a file inbox is preserved in `testdata/inbox_test.go`. This build exposes only the two tools `send` and `read_reply`.
