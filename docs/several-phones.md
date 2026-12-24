# Several phones: the first phone is the hub

[SecondPhone](../README.md) · [한국어](several-phones.ko.md)

Each AI keeps one connection, to the first phone (the hub). The hub reaches the others through the relay.

| Phones | What setup does |
| --- | --- |
| One | Connects it to your AI as `secondphone` |
| Two or more | Plug in the new phone and the hub together: setup asks "Tie this phone to the hub?" (yes by default) and names it `sp2`, `sp3`, … or `--name`. No new connection to approve |
| On its own | `setup --no-hub --name sp2`: its own entry, `secondphone-sp2` |

- **The hub is a phone that is always on:** a spare phone, charged and online. Call it `sp1`; more spare phones `sp2`, …
- **Do not use your main phone as the hub.** Add it behind the hub as `mp1`.

<img src="images/hub.en.webp" width="100%" alt="The AI connects to the hub, and the hub reaches two more phones">

```sh
npx -y github:sweetheart-dev/secondphone#v0.4.17 hub add --serial <phone> --hub-serial <hub> --name mp1
```

- Plug in both phones once. The phone pins the hub's key over the cable; no approval afterwards.
- **No cable?** Both phones set up already and one AI connected to each directly: ask it to "add sp2 to the hub sp1". It uses `phone_hub` on both. The new phone needs **AIs connect other AIs** on. Ask it to take the phone off again the same way.
- `device` left out = the hub. `device: "mp1"` = mp1. Exact names only, no wildcard. `phone_list` shows the names.
- Files (`phone_file`) go straight between the computer and that phone, not through the hub. Both phones need the version that has it.
- The phone logs each call as "Muse via sp1". `phone_resume` never goes through a hub.
- Only while you are around: on that phone, Home → **Protection & activity** → **Hub calls: 1 hour after opening**. Then it takes hub calls only for an hour after you open SecondPhone and tap its screen; switching it on opens the first hour. Off by default. It does nothing on the hub itself.
- Pause on the hub soon stops the phones behind it too, also in the middle of a call. An input that was on its way by then can still go out: to stop a phone at once, press Pause on that phone.
- If the hub loses its connection while KakaoTalk's share screen is open on another phone, that screen can stay open there.
- Cut it off on the phone: Connected clients → "sp1 (hub)" → Revoke.
- An AI that another AI let in on the hub reaches a phone behind it only while **AIs connect other AIs** is on there too. One you approved yourself is not affected.
- Revoking an AI on the hub also deletes the scripts it saved on the phones behind it, and ends the connections it let in there. A phone that is off: once it is back.
- Linked with 0.3.4 or 0.3.5? Run `hub add` again so the phone knows its own name.
- Another name: `secondphone rename sp2 kitchen` with the phone and the hub plugged in (0.4.1 or newer). Keys and approvals stay.
