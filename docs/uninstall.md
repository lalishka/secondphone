# Remove SecondPhone

```sh
secondphone uninstall --dry-run            # what would be removed, and what only you can do
secondphone uninstall                       # agents and phone; asks before removing
secondphone uninstall --agents --yes        # only AI registrations and the Mac agent, no question
```

| Target | Flag | What happens |
| --- | --- | --- |
| Claude Code, Codex, agy | `--agents` | `claude mcp remove secondphone -s user`, `codex mcp remove secondphone`, `agy mcp remove secondphone`, for each that has an entry |
| Mac agent | `--agents` | `launchctl bootout gui/<uid>/dev.sweetheart.secondphone-mac`, and the plist in `~/Library/LaunchAgents` is renamed `.removed-<date>` so it does not start at login. Its key in `~/Library/Application Support/SecondPhoneMac` stays |
| Phone app and permissions | `--phone` | Over adb: SecondPhone's accessibility service is switched off (others stay on), notification access and the battery exemption are withdrawn, then `pm uninstall dev.sweetheart.secondphone`. The address saved on the computer is set aside |
| Relay | `--relay` | The Lightsail relay recorded by `secondphone relay deploy`: see [relay.md](relay.md#remove) |

With no target flag, `uninstall` removes agents and phone. It always shows the list first and asks; `--yes` skips the question, `--dry-run` changes nothing.

Only you can do these, and `uninstall` lists them:

- Meta Muse, ChatGPT, claude.ai and Claude Duet: remove the SecondPhone connector in each app's connector settings. Pickle: ask it to forget the connection.
- On the phone: **Revoke** one AI or **Revoke All** under Paired AI on the Home tab cuts AIs off immediately, even before you remove anything else.
- Without adb: Settings → Apps → SecondPhone → Uninstall. Android removes its permissions with it.

Removing the app deletes the phone's key. A reinstall gets a new address, and every AI must pair again.
