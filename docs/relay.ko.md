# 어느 중계기를 쓸까

폰은 중계기를 거쳐 AI 와 이어집니다. 공개된 중계 코드는 내용을 보지 않고 암호화된 바이트를 넘기기만 합니다. TLS 는 폰에서 끝나고 열쇠와 인증서도 폰에 있습니다. 다만 중계기 운영자나 중계 서버·DNS 를 뚫은 사람은 마음먹으면 폰 이름의 인증서를 새로 받아 중간에서 내용을 보고 폰을 조작할 수 있습니다([security.md](security.md#what-the-relay-can-and-cannot-do), 영어). 운영자를 믿고 싶지 않으면 내 도메인에 [내 중계기](#aws-lightsail-에-띄우기)를 띄워 쓰세요.

| | 공용 중계기 `sp.log8.kr` (기본) | 내 중계기 |
| --- | --- | --- |
| 준비 | 없음 | AWS 계정, 도메인, 15분쯤 |
| 비용 | 무료 | 작은 Lightsail 한 대 월 요금(내 계정) |
| IP 주소와 접속 시각을 보는 사람 | 중계기 운영자(SecondPhone 관리자) | 나만 |
| 폰 주소 | `https://<id>.sp.log8.kr/mcp` | `https://<id>.<내 도메인>/mcp` |
| 가동 | 함께 쓰는 서버, 최선 노력 | 내가 관리 |

**공용 중계기**: 처음 써 보거나 내 폰 한두 대면 이쪽. 관리할 것이 없습니다.
**내 중계기**: 운영자를 믿고 싶지 않거나, 남의 서버에 가동을 맡길 수 없거나, 회사 규정상 접속 기록을 밖에 두면 안 되거나, 폰이 많을 때. 나중에 옮겨도 되지만 폰 주소가 바뀌어 모든 AI 를 다시 연결해야 합니다.

## AWS Lightsail 에 띄우기

```sh
secondphone relay deploy --aws --domain sp.example.com          # 계획만 보여 줌
secondphone relay deploy --aws --domain sp.example.com --yes    # 실제로 만듦
```

`--region`(기본 `ap-northeast-2`), `--profile`(기본 `AWS_PROFILE` 또는 default). 만든 뒤:

1. DNS 에 `sp.example.com`, `relay.sp.example.com`, `*.sp.example.com` A 레코드를 고정 IP 로. 프록시 CDN 은 쓰지 않습니다.
2. 각 폰: SecondPhone → 설정 → 네트워크 → 중계 주소 (호스트:포트) = `relay.sp.example.com:443`.
3. `secondphone relay status` 로 확인.
4. 새 주소로 AI 다시 연결: `secondphone connect --agent <이름>`.

지우기: `secondphone relay remove --aws`(계획) → `--yes`. 폰을 먼저 `relay.sp.log8.kr:443` 로 돌려놓고, DNS 레코드는 따로 지웁니다.

## 직접 띄우기

공개 중계 서버 `relay.sp.log8.kr`은 무료로 쓸 수 있습니다. 직접 띄우려면 Go가 설치된 곳에서:

```sh
cd relay
GOOS=linux GOARCH=amd64 go build -o secondphone-relay ./cmd/secondphone-relay
./secondphone-relay -domain sp.example.com -listen :443
```

`relay.sp.example.com`과 `*.sp.example.com`을 그 서버로 **DNS 전용**으로 연결합니다. CDN 프록시는 폰 앞에서 TLS를 끝내 버리므로 쓰지 마세요. 앱의 설정 → **네트워크** → **중계 주소 (호스트:포트)**에 `relay.sp.example.com:443`을 넣고 **저장 및 재시작**을 누릅니다. 폰 주소가 새 도메인으로 바뀌므로 AI를 다시 연결해야 합니다. `relay/cmd/fakephone`으로 어느 컴퓨터에서든 배포를 끝에서 끝까지 점검할 수 있습니다. `-production`을 붙이지 않으면 시험용(staging) 인증서를 받습니다.

### 인증서 한도

폰은 저마다 자기 이름의 인증서를 Let's Encrypt에서 받습니다. Let's Encrypt는 [등록 도메인 하나에 7일 동안 새 인증서를 50장까지](https://letsencrypt.org/docs/rate-limits/#new-certificates-per-registered-domain) 내주고, 202분마다 한 장씩 자리가 다시 생깁니다. 이 한도는 중계에 붙은 모든 폰이 함께 씁니다. 갱신은 세지 않습니다. 한도가 차도 이미 인증서가 있는 폰은 영향을 받지 않습니다.

한도에 걸린 새 폰은 중계기가 둘째 발급 기관인 [Google Trust Services](https://pki.goog/)를 열어 두었으면 저절로 그쪽에서 받습니다. 열어 두지 않았거나 그쪽도 안 되면 언제 다시 시도하는지 보여 주고, 그때 알아서 다시 신청합니다.

- 앱 데이터가 지워지는 재설치는 새 이름을 만들어 한 장을 더 씁니다. 업데이트는 이름과 인증서를 그대로 둡니다.
- 이 프로젝트가 운영하는 중계 `relay.sp.log8.kr`은 한도가 더 높습니다. 2026년 12월에 Let's Encrypt가 `log8.kr`을 7일에 300장 이상으로 올려 주었습니다. 내 도메인으로 직접 운영하는 중계는 50장에서 시작합니다.
- 내 도메인의 중계에 한 주에 새 폰이 40대 넘게 붙을 것 같으면 몇 주 앞서 위 안내에 있는 양식으로 한도를 올려 달라고 신청하세요.
- 갱신은 인증서를 준 기관에서 합니다. 그 기관에서 계속 안 되고 만료가 7일도 남지 않았을 때만 다른 기관에 신청합니다.

**둘째 기관 열기.** 처음에는 꺼져 있습니다. 중계기가 자기 Google 계정 하나로 폰의 인증서를 대신 주문합니다. 폰은 기기 열쇠로 서명한 인증서 요청서를 보내고, 중계기는 그 폰의 이름만 주문하며 다른 이름이 든 요청은 거절합니다. Google의 확인은 폰의 터널로 가고 폰이 답합니다. 인증서 열쇠는 폰을 떠나지 않고, 중계기의 계정도 폰으로 나가지 않습니다.

1. 내 Google Cloud 프로젝트에서 Public Certificate Authority API를 켜고, `roles/publicca.externalAccountKeyCreator` 역할 하나만 있는 서비스 계정을 만듭니다. 인증서에는 [Google 약관](https://pki.goog/repository/)이 적용됩니다.
2. 그 열쇠 파일을 `-google-key-file`이나 `$SECONDPHONE_GOOGLE_KEY_FILE`로 중계기에 알려 줍니다. 중계기만 읽을 수 있게 두세요. 모든 사용자가 읽을 수 있는 파일은 거절합니다. 이 열쇠는 계정을 열 때 한 번만 쓰고, 계정은 `-cache` 폴더의 `second-ca-account.json`에 둡니다.
3. `-second-ca-file`이 가리키는 파일에 `google` 한 줄을 적습니다. 중계기는 `SIGHUP`을 받을 때와 30초마다 이 파일을 읽으니, 비우면 재시작 없이 꺼집니다. 다른 글자가 있어도 꺼집니다. 끄면 갱신을 포함해 아무것도 주문하지 않습니다. Google 인증서를 받은 폰은 그 인증서를 계속 쓰다가 만료 7일 전부터 Let's Encrypt에 신청합니다.

나중에 그 프로젝트를 지우지 마세요. 중계기의 계정이 끝나 그 폰들이 갱신하지 못합니다. 다른 프로젝트로 새로 시작하려면 열쇠 파일을 바꾸고 `second-ca-account.json`을 지웁니다.

Google은 프로젝트 하나에서 [한 시간에 100건](https://docs.cloud.google.com/certificate-manager/docs/quotas)까지 주문을 받습니다. 중계기는 그보다 적게 주문합니다. 새 인증서는 한 시간에 50건, 갱신은 따로 30건이라 새 폰이 몰려도 갱신이 밀리지 않습니다. 새 인증서는 IP 하나에 한 시간 3건까지, 폰 하나는 하루 5건까지입니다. Google 장애로 실패한 주문은 폰의 몫에서 빼지 않습니다.

### 파일과 한 달 통신량

AI가 `phone_file`(앱 0.4.18 이상)로 옮기는 파일은 컴퓨터가 폰과 같은 와이파이에 있지 않으면 중계기를 지납니다. 서버 요금제에는 한 달 통신량이 정해진 경우가 많고, [Lightsail은 들어온 양과 나간 양을 둘 다 셉니다](https://docs.aws.amazon.com/lightsail/latest/userguide/amazon-lightsail-faq-data-transfer-allowance.html). 그래서 1GB 파일은 2GB를 씁니다.

`-files-off-file /etc/secondphone-relay/files-off`를 주면, 그 파일이 있는 동안 폰은 중계기로 새 파일을 보내거나 가져오지 않습니다. 멈추려면 파일을 만들고, 다시 열려면 지웁니다. 재시작은 필요 없습니다. 폰은 새로 옮기기 전에 `https://relay.<domain>/files`(`on` 또는 `off`)를 읽고 그 답을 1분 동안 씁니다. 이미 가던 파일은 끝까지 갑니다. 다른 것은 그대로라 AI는 폰을 계속 쓰고, 같은 와이파이에서는 파일도 갑니다. 폰이 이 주소를 읽지 못하거나 중계기가 옛 버전이면 파일을 허용합니다. 중계기가 그 파일을 확인하지 못할 때도 허용하고, 로그에 남깁니다.

**한 달 양이 차면 저절로 멈추기.** `relay/deploy/files-month.sh`가 서버로 들어온 양과 나간 양을 더해, 800GB가 되면 내 `files-off` 옆에 `files-off.month`를 만듭니다. 다음 달이 되고 하루가 지나면 그것만 지우고 내가 만든 것은 건드리지 않습니다. 서버를 껐다 켜도 합은 줄지 않습니다. `deploy.sh`는 이것을 설치하지 않습니다. 서버에서 한 번 실행하세요.

```sh
sudo install -D -m 755 files-month.sh /usr/local/lib/secondphone-relay/files-month.sh
sudo install -m 644 secondphone-files-month.service secondphone-files-month.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now secondphone-files-month.timer
```

스크립트는 root가 돌리므로, 이 파일들은 위 명령이 둔 그대로 root만 고칠 수 있게 두세요. 양을 바꾸려면 `/etc/secondphone-relay/files-month.env`에 `LIMIT_GB=400`처럼 적습니다. 처음 돈 때부터 세므로, 첫 달에는 이미 쓴 만큼 낮춰 적으세요. 들어온 양과 나간 양은 `/var/lib/secondphone-files-month/state`에 따로 적습니다. 읽지 못하는 것이 있으면 아무것도 바꾸지 않고 실패합니다. 까닭은 `systemctl status secondphone-files-month`에 나옵니다. 달이 바뀐 것은 하루 동안 이어져야 믿습니다(`NEW_MONTH_RUNS`, 288번). 그래서 시계가 하루 안쪽으로 잠깐 틀려도 멈춘 것이 풀리거나 합이 줄지 않고, 고칠 것도 없습니다. AWS는 양이 달마다 새로 시작한다고만 하고 몇 시인지는 밝히지 않습니다. 스크립트는 UTC 달력의 달을 씁니다. 800과 요금제의 1,024GB 사이를 비워 둔 데는 그 까닭도 있습니다.

### 연결 제한

한 IP 에서 폰 하나로 동시에 여는 연결은 기본 48개입니다(`-max-streams-per-ip`). 회사나 학교처럼 여러 AI 가 IP 하나를 같이 쓰는 경우를 생각한 값입니다. 폰 하나의 전체 한도(`-max-streams`, 64)와 IP 하나의 전체 한도(`-max-conns-per-ip`, 64)보다 작게 두세요. 48개가 다 찼거나 폰의 64개가 다 차서 새 연결의 자리가 없으면, 같은 IP의 연결 가운데 10초 넘게 쉰 것 하나를 닫고 그 자리를 줍니다. 답을 기다리는 호출과 옮기는 중인 파일은 쉬는 것이 아니라서 이 때문에 닫히지 않습니다. 쉬는 연결이 없으면 거절합니다. 다만 IP 하나의 전체 한도 64개(`-max-conns-per-ip`, 모든 폰과 그 IP 에 있는 폰의 터널을 합친 수)가 다 찼을 때는 이렇게 자리를 바꾸지 않습니다. 어느 폰으로 가는 연결인지 알기 전에 세기 때문에, 쉬는 연결이 있어도 하나가 닫힐 때까지 거절합니다.

제한에 걸리면 연결을 끊고 로그에 어떤 제한인지, 시각, 폰 ID 앞 6자리를 남깁니다. IP 는 남기지 않습니다. 되풀이되면 1분에 한 줄로 묶습니다. 새 연결에 자리를 주려고 쉬는 연결을 닫은 횟수는 폰 이름 없이 따로 한 줄로 셉니다(`limit reached -max-streams, resting connections closed for new ones`).

```
2026/12/22 16:28:33 limit reached -max-streams-per-ip phone nnwcwd…
```

TLS 가 폰에서 끝나 중계기에는 그 이름의 인증서가 없으므로 429 나 503 같은 HTTP 답은 보낼 수 없습니다. 모든 제한은 [relay.md](relay.md#build-and-run-it-yourself)의 표에 있습니다.
