---
name: secondphone-relay
description: Use when the user asks whether to use the public SecondPhone relay (sp.log8.kr) or their own, wants to self-host, deploy, check or remove a relay on AWS Lightsail, or asks who can see their phone's traffic. Triggers include "내 중계 서버", "relay 직접 띄워", "self-host the relay", "Lightsail relay", "sp.log8.kr 말고".
---

# Choose and run a relay

The public relay `sp.log8.kr` is the default and needs nothing. Read docs/relay.md with the user to decide; summarize the choice in two sentences.

## Deploy your own (AWS Lightsail)

1. Needs: the AWS CLI signed in to the user's own account (`aws configure` or a named profile), and a domain whose DNS they control.
2. Plan: `secondphone relay deploy --aws --domain <sp.example.com> [--region R] [--profile P]`. Nothing is created without `--yes`. Show the plan and the monthly cost note.
3. Create only after the user says so: add `--yes`. It prints the static IP and three DNS A records: `<domain>`, `relay.<domain>`, `*.<domain>`. The user creates them at their DNS provider (no proxying CDN).
4. On each phone: Settings → Network → Relay address = `relay.<domain>:443`. The phone gets a new address under that domain, so every AI connects again (skill secondphone-connect).
5. Check: `secondphone relay status`.

## Remove

`secondphone relay remove --aws` shows the plan; `--yes` deletes the instance and releases the IP. Set phones back to `relay.sp.log8.kr:443` first.

Never run `--yes` against an account the user did not name.
