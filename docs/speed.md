# Speed

[SecondPhone](../README.md) · [한국어](speed.ko.md)

These numbers are an earlier baseline measured with DroidPod, the app SecondPhone is built on, before the relay transport. They are **not a SecondPhone benchmark**. The task was sending a KakaoTalk message to a self-chat on a Galaxy S24+:

| Assistant | Time | Why |
|---|---|---|
| Meta Muse | **27.7 s** | sent one script with 18 steps |
| Pickle | **121.3 s** | 13 separate tool calls |

The earlier baseline measured the full request-to-message interval. Before adding the current KakaoTalk restrictions, we measured the same task using SecondPhone's saved `kakao_send` recipe, on the same model of phone with KakaoTalk 26.11.0 and Wi-Fi. These are historical measurements.

| SecondPhone measurement | Time | Conditions |
|---|---:|---|
| Saved recipe alone | **4.24 s** | Server execution time, one run on the phone |
| Muse, prompt to message | **46.8–111.7 s** | Five successful sends in seven trials with one-time site permissions, including repeated approvals |
| Muse, prompt to message | **10.45 s** | One successful trial after Muse remembered site permission, no additional approval prompt |

Remembering site permission covers `log8.kr` and its subdomains in Muse. These are individual measurements on one phone; results vary by assistant, permissions and network. See [the detailed measurements](benchmarks.md), including the two unsuccessful trials and the timing interval for one send.

## Several steps in one call

Much of the time goes into the AI's turns between the steps. An AI that knows the next steps can send them together with `phone_script`, and the phone does them one after another:

```json
{"steps": [{"open": "Settings"}, {"tap": "Search"}, {"type": "dark mode", "into": "Search"}], "expect": "Dark mode"}
```

It stops at the first step that is not known to have worked and says which one, why, and what is on the screen. See [the tool reference](../app/docs/tools.md#several-steps-in-one-call).

## What was checked on SecondPhone v0.1.0

One run on one Galaxy S24+, through the public relay, with Meta Muse. Times include the one-time approval steps, so they are not comparable with the table above.

| Step | Time |
|---|---|
| `phone_status` after connecting | 48.6 s |
| Calculator, 321 × 654 (the phone showed 209,934) | 75.2 s |
