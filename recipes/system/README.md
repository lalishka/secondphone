# System recipes

Recipes that use the phone itself and no particular app.

## `notification_summary`

Counts the notifications the phone is holding, grouped by app and conversation title.

| Argument | Type | Required | Meaning |
|---|---|---|---|
| `package` | string | no | Only this app, for example `com.kakao.talk` |
| `limit` | integer | no | How many notifications to look at, 1 to 50 (default 50) |

```json
{"status": "ok", "total": 3, "groups": [
  {"package": "com.kakao.talk", "title": "Family", "count": 2, "latest_posted_at": 1766040000000, "replyable": true}
]}
```

- Read-only. It opens no app, taps nothing and sends nothing, so nothing is marked as read.
- It never returns message text or reply keys. To read or answer a notification, use `phone_notifications` and `phone_reply_notification` directly.
- Status: run against a mock only. It has not been run on a real phone yet, so the manifest says `verified: false`.
