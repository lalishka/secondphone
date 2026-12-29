<div align="center">

# SecondPhone 세컨폰

[![Android 8.0+ arm64](https://img.shields.io/badge/Android-8.0%2B%20%C2%B7%20arm64-3DDC84)](docs/install.ko.md) [![최신 릴리스](https://img.shields.io/github/v/release/sweetheart-dev/secondphone?sort=semver)](https://github.com/sweetheart-dev/secondphone/releases/latest)

**AI에게 두 번째 폰을.**
내가 고른 안드로이드 폰에서 AI가 앱을 열고, 화면을 읽고, 누르고, 입력하고, 답장합니다.

<img src="docs/images/hero.webp" width="100%" alt="작은 로봇이 웃는 폰의 화면을 누르고, 폰에서 채팅·알림·계산기가 튀어나오는 그림">

루팅 없음 · 켜 둘 PC 없음 · 따로 가입 없음

[English](README.md) · [설치](#설치-3단계) · [AI 연결](#ai-연결) · [금지 앱](#금지-앱-정하기) · [막힐 때](#막힐-때) · [위험 알아 두기](#위험-알아-두기)

</div>

## 여기서 시작

폰을 컴퓨터에 꽂고, Claude Code·Codex·agy 중 쓰는 AI에게 이 말을 붙여 넣으세요.

```text
내 폰에 설치해 줘: https://github.com/sweetheart-dev/secondphone
```

AI가 어떤 AI로 폰을 쓸지 묻고, 나머지를 차례로 안내합니다. 직접 하려면 세 단계입니다.

## 설치 3단계

<img src="docs/images/steps.ko.webp" width="100%" alt="세 단계: 1 꽂기, 2 실행, 3 승인">

안드로이드 8.0 이상 폰(arm64), **데이터** USB 케이블, [Node.js](https://nodejs.org) 20 이상이 깔린 맥이나 리눅스 컴퓨터가 필요합니다.

안드로이드 8.0과 8.1은 세컨폰 0.5.0부터 지원합니다. 안드로이드 8부터 10까지는 앱을 다시 시작하거나 일시정지한 뒤 홈에서 **스크린샷 허용**을 다시 눌러 주세요. 원격 화면 잠금은 안드로이드 9부터 됩니다.

[0.5.0](docs/releases/v0.5.0.md)은 갤럭시 S7(SM-G930S, 8.0) 한 대에서 실기 시험을 했습니다. 8.1은 Robolectric으로만 확인했습니다.

### 1. 꽂기

1. 폰에서 설정 → 휴대전화 정보(갤럭시: → 소프트웨어 정보) → **빌드번호**를 7번 누릅니다.
2. 설정 → **개발자 옵션**(픽셀: 시스템 안) → **USB 디버깅**을 켭니다.
3. 케이블을 꽂고 폰 잠금을 푼 뒤, **이 컴퓨터에서 항상 허용**에 체크하고 **허용**을 누릅니다.

### 2. 실행

```sh
npx -y github:sweetheart-dev/secondphone#v0.6.1 setup --usb --agent claude
```

다른 AI를 쓰면 `claude` 자리에 [표](#ai-연결)의 이름을 넣습니다.

### 3. 승인

Claude Code에 `/reload-plugins`를 입력하고, `/mcp` → **secondphone** → **Authenticate**를 고릅니다. 열린 브라우저 화면에서 **코드 대신 폰에서 승인**을 누르면 케이블이 승인합니다. 그때까지 케이블을 꽂아 두세요(30분).

끝입니다. 이제 케이블을 뽑아도 됩니다. 폰은 충전하고 인터넷에 연결해 두세요. 컴퓨터는 꺼도 됩니다.

## 써 보기

평소 말하듯 시키면 됩니다.

> "계산기 열고 321 × 654 계산해 줘."
>
> "놓친 알림 알려 주고, 마지막 거에 '고마워'라고 답해 줘."
>
> "카톡 나와의 채팅에 '10분 늦어'라고 보내 줘."

## AI 연결

모든 AI가 같은 주소(홈 탭 → **MCP URL**)를 쓰고, 처음 한 번만 승인합니다.

| AI | `--agent` | 설치 뒤 할 일 |
|---|---|---|
| [Claude Code](docs/agents/claude.ko.md) | `claude` | `/reload-plugins`, 그다음 `/mcp` → Authenticate |
| [Codex](docs/agents/codex.ko.md) | `codex` | `codex mcp login secondphone`, 그다음 새 세션 |
| [agy](docs/agents/agy.ko.md) | `agy` | 새 세션 열기 |
| [Meta Muse](docs/agents/muse.ko.md) | `muse` | MCP URL로 커스텀 커넥터 추가 |
| [ChatGPT](docs/agents/chatgpt.ko.md) | `chatgpt` | MCP URL로 커스텀 커넥터 추가 |
| [Gemini](docs/agents/gemini.ko.md) | — | MCP URL로 커스텀 커넥터 추가 |
| [Claude 앱(Duet)](docs/agents/duet.ko.md) | `duet` | MCP URL로 커스텀 커넥터 추가 |
| [피클](docs/agents/pickle.ko.md) | `pickle` | 폰에서 복사한 설정 프롬프트 붙여 넣기 |

OAuth를 쓰는 원격 MCP 서버에 붙을 수 있는 다른 AI도 됩니다. 코드, 읽기 전용, 손으로 등록하기는 [docs/agents](docs/agents/README.ko.md)에 있습니다. 폰이 여러 대면 [첫 폰이 허브](docs/several-phones.ko.md)입니다.

## 금지 앱 정하기

<img src="docs/images/blocked-apps.ko.webp" width="100%" alt="전화·설정·채팅·카메라·캘린더·음악 앱은 허용, 은행 앱 하나는 금지">

승인한 AI는 전화와 설정까지 모든 앱을 쓸 수 있습니다. **금지 목록에 있는 앱만 못 씁니다.** 새로 설치하면 SecondPhone이 아는 결제·은행·증권 앱이 목록에 들어 있습니다. 한 번 확인하고 더 막을 앱을 넣으세요.

SecondPhone → 홈 → **보호 및 활동** → **보호하는 앱** → **변경**.

금지한 앱은 AI가 열거나 읽거나 캡처하거나 누를 수 없고, 그 앱의 알림도 AI에게 보이지 않습니다.

AI를 잠깐 멈추려면 홈에서 **일시정지**, 완전히 끊으려면 **연결 해제**를 누릅니다. 스위치 전체는 [내 손으로 통제하기](docs/control.ko.md)에 있습니다.

## 막힐 때

아래 명령은 상태를 점검합니다. 바꾸는 것은 하나뿐입니다. 0.4.12 전에 설치한 폰이면 세컨폰이 [자기 접근성을 다시 켤 수 있게](docs/security.md#turning-accessibility-back-on)(영어) 허용합니다.

```sh
npx -y github:sweetheart-dev/secondphone#v0.6.1 doctor
```

| 이렇게 보이면 | 이렇게 하세요 |
|---|---|
| 충전은 되는데 폰을 못 찾음 | 데이터 케이블을 컴퓨터에 바로 꽂고, 폰의 USB 알림에서 **파일 전송**을 고릅니다 |
| "unauthorized" | 뺐다 다시 꽂고 폰에서 **허용**을 누릅니다 |
| `/mcp`에 `secondphone`이 없음 | Claude Code 새 세션을 엽니다 |
| 승인 시간(30분)이 지남 | 위 명령에서 `doctor`를 `approve`로 바꿔 실행합니다 |
| Claude Code가 안 깔려 있음 | `--agent`로 쓰는 AI를 적거나 `--no-claude`를 붙입니다 |
| 일시정지 상태 | 폰에서 **재개**를 누르거나, 케이블을 꽂고 `secondphone resume`을 실행합니다. AI는 폰에서 허용해 둔 때만 `phone_resume`으로 풀 수 있습니다 |
| 폰이 재부팅됨 | 잠금을 한 번 풀어 줍니다. AI만 쓰는 남는 폰이면 [화면 잠금을 없애](docs/install.ko.md#손-없이-재부팅-넘기기) 이 일을 덜 수 있습니다 |
| 케이블이 없음 | [Wi-Fi로 설치](docs/install.ko.md#고급-케이블-대신-wi-fi)합니다 |

그래도 안 되면 [Discussions](https://github.com/sweetheart-dev/secondphone/discussions)에 물어보세요.

## 원리

<img src="docs/images/how-it-works.ko.webp" width="100%" alt="AI, 중계, 폰: 잠긴 봉투가 중계를 지나가고 열쇠는 폰만 갖고 있는 그림">

- **폰이 먼저 밖으로 연결합니다.** 공유기 설정도, 포트 포워딩도, VPN도 필요 없습니다.
- **중계 서버는 잠긴 봉투를 전달만 합니다.** 폰 이름(`<폰ID>.sp.log8.kr`)만 보고 길을 정하며 내용을 풀지 않습니다.
- **열쇠는 폰에만 있습니다.** 폰이 직접 HTTPS 인증서를 받고, 개인 키는 폰 밖으로 나가지 않습니다.

공용 중계 서버는 무료입니다. [직접 운영](docs/relay.ko.md)할 수도 있습니다. 보안 모델과 한계는 [docs/security.md](docs/security.md)(영어)에 있습니다.

### setup이 하는 일

서명된 앱을 설치하고, 권한을 켜고, AI를 등록하고, 승인을 준비합니다. `setup --dry-run`은 아무것도 바꾸지 않고 계획만 보여 줍니다. 바뀌는 것 전부와 되돌리는 법은 [docs/install.ko.md](docs/install.ko.md#setup이-하는-일)에 있습니다.

## 어떤 폰을 쓰나

내 것이거나 써도 되는 안드로이드 8.0 이상 arm64 폰이면 됩니다. **공폰이 가장 좋습니다.** 폰에 계정과 개인 정보가 적을수록 AI가 보고 할 수 있는 일도 줄어듭니다. 평소 쓰는 폰도 되지만 아래를 먼저 읽어 주세요.

## 위험 알아 두기

- **승인한 AI는 나처럼 움직입니다.** 금지하지 않은 모든 앱에서 화면을 읽고, 누르고, 입력하고, 전화를 걸고, 설정을 바꾸고, 내 계정으로 메시지를 보낼 수 있습니다. 읽기 전용으로 승인하면 볼 수만 있습니다.
- **제어 권한이 있는 AI는 파일을 주고받을 수 있습니다.** **일시정지**를 누르면 [파일 전송](docs/security.md#files)도 취소됩니다.
- **AI가 세컨폰 화면에서 앱 보호를 해제하거나 다른 AI를 승인할 수 있습니다.** 0.6.0부터 새로 설치하면 켜져 있습니다. 업데이트하면 0.5.0의 기본 꺼짐을 포함해 기존 상태가 유지됩니다. 막으려면 **보호 및 활동**에서 [AI 가 세컨폰 화면도 조작](docs/control.ko.md#ai-가-세컨폰-화면도-조작)을 끄세요. AI가 다른 AI를 승인하지 못하게 하려면 **AI 가 다른 AI 연결하기**도 끄세요.
- **비밀번호 칸과 클립보드도 포함됩니다.** 비밀번호 칸에 입력할 수 있고, 복사해 둔 비밀번호 같은 민감한 클립보드도 읽을 수 있습니다. 그 값은 그 AI에게만 가고 최근 활동이나 로그에는 남지 않습니다.
- **연결된 AI가 다른 AI를 들일 수 있습니다.** 새로 설치한 폰에서는 제어 권한으로 승인한 AI가 나에게 묻지 않고 다른 AI를 승인하고 해제할 수 있습니다. 할 때마다 폰에 알림이 뜹니다. 이렇게 들어온 AI는 폰을 쓸 수 있지만 또 다른 AI를 들이지는 못하고, 들인 AI를 해제하면 함께 끊깁니다. 끄기: 홈 → **보호 및 활동** → **AI 가 다른 AI 연결하기**. 0.4.12 이전 버전에서 업데이트한 폰은 직접 켤 때까지 꺼져 있습니다([자세히](docs/security.md#approval-by-a-connected-ai), 영어).
- **setup이 세컨폰에 강한 안드로이드 권한을 줍니다.** 이름은 `WRITE_SECURE_SETTINGS`이고, 이 권한이 있는 앱은 보호된 설정을 여럿 바꿀 수 있습니다. 세컨폰은 한 가지에만 씁니다. 안드로이드가 세컨폰의 접근성 서비스를 껐을 때 폰을 만지지 않고 다시 켜는 일입니다. 직접 끄면 꺼진 채로 둡니다. AI가 이 권한으로 다른 설정을 바꿀 수는 없습니다([자세히, 거두는 법](docs/security.md#turning-accessibility-back-on), 영어).
- **글에 속을 수 있습니다.** 화면에 뜬 메시지나 웹페이지가 AI에게 지시를 내리려 할 수 있습니다.
- **앱 약관은 내가 지킵니다.** 자동화를 제한하는 앱이 있고, AI가 한 일은 내가 한 일이 됩니다.
- **스크립트와 기본 레시피는 묻지 않고 실행됩니다.** `kakao_share_send`는 내 계정으로 카카오톡 메시지를 보냅니다. 설정 → **스크립트**에서 하나씩 끌 수 있습니다.
- **다른 자동화 도구와 부딪힐 수 있습니다.** mobile-mcp나 `uiautomator`가 UiAutomation을 잡고 있으면 SecondPhone이 화면을 볼 수 없습니다. 무엇이 잡고 있는지 `doctor`가 보여 줍니다.
- **중계 서버 운영자는 접속 정보를 봅니다.** IP 주소, 폰의 호스트 이름, 통신 시각과 크기가 보입니다. 공개된 중계 코드는 내용을 보지 않고 넘기기만 하지만, 운영자나 서버·DNS를 뚫은 사람은 마음먹으면 폰 이름의 인증서를 새로 받아 중간에서 내용을 보고 폰을 조작할 수 있습니다([자세히](docs/security.md#what-the-relay-can-and-cannot-do), 영어). 운영자를 믿고 싶지 않으면 [내 중계 서버와 내 도메인](docs/relay.ko.md)을 쓰세요.

언제나 남는 것: 내가 정한 금지 앱 목록, 일시정지, 폰의 PIN, 첫 AI의 승인(**AI 가 다른 AI 연결하기**를 끄면 새 AI마다), 업데이트 서명 검사.

## 로드맵

<img src="docs/images/roadmap.ko.webp" width="100%" alt="지금, 다음, 나중 세 칸으로 된 로드맵. 아래 목록과 같은 내용">

- **지금:** 명령 하나로 USB 설치 · 폰에서 한 번 눌러 새 AI 승인 · 허브 하나로 여러 폰
- **다음:** 음량 키로 비상 정지 · 더 빠른 화면 읽기 · 앱 레시피 추가
- **나중:** 선택형 Shizuku 모드 · 32비트 ARM 폰 · Windows에서 시험한 설치

## 더 보기

| 문서 | 내용 |
|---|---|
| [설치 자세히](docs/install.ko.md) | 옵션, Wi-Fi, 컴퓨터 없이, 받은 파일 확인, 업데이트 |
| [내 손으로 통제하기](docs/control.ko.md) | 일시정지, 연결 해제, 금지 앱, 활동 기록 |
| [폰 여러 대](docs/several-phones.ko.md) | 허브, 이름, 본폰 |
| [레시피](recipes/README.md) (영어) | 한 번에 끝내는 앱 작업 |
| [속도](docs/speed.ko.md) | 측정값과 조건 |
| [지우기](docs/uninstall.md) (영어) | 앱, 권한, 커넥터 지우기 |
| [기여하기](CONTRIBUTING.md) (영어) | 저장소 구조와 시험 |

보안 문제는 이슈 대신 [비공개 권고](https://github.com/sweetheart-dev/secondphone/security/advisories/new)로 알려 주세요. 영어 README와 다르면 영어 쪽이 기준입니다.

## 만든 사람과 바탕

SecondPhone은 HyunSeob님의 [DroidPod](https://github.com/HyunSeob/droidpod)(MIT)에서 출발했습니다. 접근성 연결, MCP 도구, OAuth 흐름이 이 앱의 바탕입니다. SecondPhone은 중계 방식, 폰에 있는 인증서, 명령 하나로 끝나는 설치를 더했습니다.

[MIT 라이선스](LICENSE)
