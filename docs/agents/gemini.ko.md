# Gemini

[English](./gemini.md)

컴퓨터의 Gemini 웹에서 한 번만 추가합니다. 구글은 이것을 **Custom app**이라고 부르며, 추가한 뒤에는 Gemini 모바일 앱에서도 쓸 수 있습니다. 구글 도움말이 영어로만 나와서 메뉴 이름도 영어로 적었습니다.

1. gemini.google.com → **Settings** → **Connected Apps**(없으면 **Personal Intelligence** → **Connected Apps**). **Custom apps** 아래에서 **Add a custom app**을 누릅니다. 계정에 따라 커넥터(**Connectors**) → **+ Custom**으로 보이기도 합니다.
2. MCP 서버 주소 `https://<phone-id>.sp.log8.kr/mcp`(홈 탭 → MCP URL)를 넣습니다. Client ID와 secret은 비워 둡니다. Gemini가 스스로 등록합니다(Dynamic Client Registration). **Next**를 누르고 화면을 따라갑니다.
3. 승인 페이지: 폰 홈 탭에서 **새 AI 연결**을 누르고, 나온 코드를 승인 페이지에 입력합니다. 코드는 10분 동안만 쓸 수 있고, 채팅창에 붙여 넣지 않습니다. **코드 대신 폰에서 승인**을 누르고, 화면에 나온 숫자를 폰에서 눌러도 됩니다. _[screenshot: consent-page]_ <!-- capture: consent-page -->
4. 새 대화에서 `@`를 입력해 SecondPhone을 고르고 phone_status를 부탁합니다.

- 허용을 묻는 창: 도구마다 허용할지 묻는 창은 SecondPhone이 아니라 Gemini가 띄웁니다. Gemini의 권한 검토 화면에서 매번 묻지 않게 바꿀 수 있습니다. 구글 도움말에는 이 화면 설명이 없고, 쓰기 동작은 직접 확인해야 한다고 적혀 있어 일부 창은 계속 나올 수 있습니다.
- 지우기: **Settings** → **Connected Apps** → SecondPhone → **More details** → **Remove app**(**Disconnect**는 목록에 남겨 둡니다). 메뉴 이름은 바뀔 수 있습니다.

## Gemini는 아직 스크린샷을 못 봅니다

2026-12-22 현재 웹과 모바일 앱의 Gemini는 `phone_screenshot`이 보낸 그림을 받지 못합니다. SecondPhone은 MCP 표준대로 `image` 블록과 크기·회전을 적은 글 블록을 보내지만, 모델에는 글만 전달됩니다.

- **할 수 있는 것:** 버튼과 글자 목록(노드)이 나오는 일반 앱. Gemini가 그림 대신 이 목록을 읽습니다.
- **못 하는 것:** 대부분의 게임처럼 노드가 없는 화면, 그림 속에만 있는 내용.
- **근거:** 다른 MCP 서버의 개발자도 [GemBridge 이슈 #1](https://github.com/mingzi206-gh/GemBridge/issues/1)에서 같은 증상을 알렸습니다. Gemini 웹이 `image` 블록을 모델에 넘기기 전에 버리고, `resource`와 `resource_link`도 소용없다고 합니다. 구글이 공식으로 확인한 내용은 아닙니다.
- **대안:** 그림을 열 수 있는 AI를 씁니다. Antigravity CLI([agy](./agy.ko.md))도 Gemini 모델을 씁니다. agy는 그림을 파일로 저장해 경로를 알려 주고, 모델이 그 파일을 열어 봅니다. 그림이 없다고 답하면 저장된 파일을 열어 보라고 말합니다.

## 이용 조건

[구글 도움말](https://support.google.com/gemini/answer/17209137)을 2026-12-22에 읽고 옮겼습니다.

- 만 18세 이상이고 미국에 있어야 합니다. 다른 나라에서도 될 수 있지만 구글이 보장하지는 않습니다.
- 개인 구글 계정으로 로그인해야 합니다. 회사·학교 계정은 아직 안 됩니다.
- **History**(활동 기록)가 켜져 있어야 합니다. 끄면 Custom app을 쓸 수 없습니다.
- 영어만 지원하며, Gemini 모바일 앱과 gemini.google.com에서 쓸 수 있습니다. 추가는 웹에서만 됩니다.

구글은 외부 MCP 서버를 통제·감시·보호하지 않으며, Gemini가 대화와 그 밖의 정보를 Custom app에 넘길 수 있다고 안내합니다.

## 확인한 것

- 2026-12-22 확인: Gemini 웹이 폰 한 대에 연결해 상태를 읽었습니다.
- 2026-12-22 확인: Gemini 웹에 게임을 시켰더니 크기와 회전만 오고 그림은 없으며 노드는 0개라고 답했습니다. 모바일 앱은 따로 시험하지 않았습니다.
- 2026-12-22 확인: agy 1.6.1과 Gemini 모델을, SecondPhone과 같은 형식의 블록을 보내는 컴퓨터 안 시험 서버에 붙였습니다. 저장된 파일을 연 3번은 무작위 글자·색·위치를 모두 맞혔고, 다른 도구를 쓰지 말라고 한 2번은 그림을 보지 못했습니다. agy를 실제 폰에 연결한 시험은 아직입니다.
- 확인 전: 누르기와 입력, [허브](../several-phones.ko.md)를 거쳐 다른 폰 쓰기.
