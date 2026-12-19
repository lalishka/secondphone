# Which relay?

A phone reaches its AIs through a relay. The relay forwards encrypted bytes: TLS ends on the phone, which holds the key and its own certificate, so the relay cannot read requests or answers ([security.md](security.md), [network-map.md](network-map.md)).

| | Public relay `sp.log8.kr` (default) | Your own relay |
| --- | --- | --- |
| Setup | Nothing | AWS account, a domain, about 15 minutes |
| Cost | Free | A small Lightsail instance per month, billed to you |
| Who sees IP addresses and timing | The relay operator (SecondPhone maintainer) | Only you |
| Phone address | `https://<id>.sp.log8.kr/mcp` | `https://<id>.<your domain>/mcp` |
| Uptime | Shared, best effort | Yours to keep up |
| Limits | Per-phone and per-IP connection limits for everyone | Your own (`secondphone-relay -h`) |

**Pick the public relay** if you want to try SecondPhone or run one or two phones for yourself. Nothing to maintain.

**Pick your own relay** if you must not depend on a third party for availability, if your organisation forbids sending connection metadata to one, or if you run many phones. Moving later is possible, but each phone gets a new address and every AI must connect again.

## Deploy on AWS Lightsail

Needs the [AWS CLI](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html) signed in to your own account and a domain whose DNS you control.

```sh
secondphone relay deploy --aws --domain sp.example.com              # plan only: lists every aws call
secondphone relay deploy --aws --domain sp.example.com --yes        # create it
```

Options: `--region` (default `ap-northeast-2`), `--profile` (default `AWS_PROFILE` or `default`). What `--yes` does, in order:

1. `aws sts get-caller-identity`: shows which account will be billed.
2. `aws lightsail create-instances`: Ubuntu 24.04, bundle `nano_3_0`, with a boot script that installs the official Go toolchain, builds `secondphone-relay` from this repository's `main` and runs it under systemd as an unprivileged user.
3. `allocate-static-ip`, then `attach-static-ip` once the instance runs.
4. `put-instance-public-ports`: 443 for the relay and 22 for Lightsail's browser SSH.
5. `get-static-ip`: prints the address and records the relay in `~/.config/secondphone/relay-aws.json`.

Then:

1. At your DNS provider, create A records for `sp.example.com`, `relay.sp.example.com` and `*.sp.example.com` pointing at the static IP. Do not put a proxying CDN in front: the relay routes by TLS server name.
2. On each phone: SecondPhone → Settings → Network → **Relay address (host:port)** = `relay.sp.example.com:443`.
3. `secondphone relay status` shows the instance state and whether `relay.<domain>` answers. The relay obtains its own certificate on the first connection.
4. Connect your AIs to the new address: `secondphone connect --agent <name>`.

The boot script builds from `main`. To pin a version, deploy, then on the instance re-run `go install github.com/sweetheart-dev/secondphone/relay/cmd/secondphone-relay@<commit>` and restart the service.

## Remove

```sh
secondphone relay remove --aws          # plan
secondphone relay remove --aws --yes    # delete the instance and release the IP
```

Set phones back to `relay.sp.log8.kr:443` first, and delete the DNS records afterwards.

## Other hosts

Any Linux host with a public IP and port 443 works: run `secondphone-relay -domain <domain>` (see `relay/cmd/secondphone-relay`) and create the same three DNS records.
