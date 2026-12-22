# AI 연결하기

모든 AI 는 같은 MCP 주소로 붙고, 폰에서 한 번 승인합니다. `secondphone connect --agent <이름>` 이 CLI 는 직접 등록하고, 앱은 누를 곳을 알려 줍니다.

| AI | 안내 | 방법 |
| --- | --- | --- |
| Claude Code | [claude.ko.md](claude.ko.md) | CLI: 자동 등록 |
| Codex CLI | [codex.ko.md](codex.ko.md) | CLI: 자동 등록 |
| Antigravity CLI (agy) | [agy.ko.md](agy.ko.md) | CLI: 자동 등록 |
| Meta Muse | [muse.ko.md](muse.ko.md) | 앱: 직접 커넥터 추가 |
| Pickle | [pickle.ko.md](pickle.ko.md) | 앱: 직접 커넥터 추가 |
| ChatGPT (Dot) | [chatgpt.ko.md](chatgpt.ko.md) | 앱: 직접 커넥터 추가 |
| Gemini | [gemini.ko.md](gemini.ko.md) | 앱: 직접 커넥터 추가 |
| Claude Duet | [duet.ko.md](duet.ko.md) | 앱: 직접 커넥터 추가 |

화면 캡처는 아직 없습니다. `<!-- capture: 이름 -->` 자리 표시와 [captures.md](captures.md) 목록을 보세요.

## 주소, 코드, 승인

홈 탭에 폰의 **MCP URL**이 보입니다: `https://<폰ID>.sp.log8.kr/mcp`

| AI | 방법 |
|---|---|
| **Claude Code** | `setup`이 등록합니다. 손으로 하려면 `secondphone connect --agent claude --url <MCP URL>`. 그다음 열려 있는 Claude Code 세션에 `/reload-plugins` 를 입력하고(세션이 열려 있는 동안 추가한 서버는 이걸 하기 전까지 안 보입니다) `/mcp` → **secondphone** → **Authenticate**. 그래도 목록에 없으면 새 세션을 엽니다. 등록 확인은 `claude mcp get secondphone`. 두 번째 폰은 `secondphone-2` 같은 자기 이름을 받고, 명령이 그 이름을 출력합니다 |
| **Codex**, **agy** | `--agent codex` 나 `--agent agy` 가 등록합니다. Codex: `codex mcp login secondphone` 뒤 새 세션. agy: 새 세션 |
| **커넥터를 추가할 수 있는 AI** (Meta Muse 등) | MCP URL로 원격 MCP 커넥터를 추가하고 동의 화면에서 승인합니다. 커넥터는 계정에 붙으므로 그다음부터는 어느 기기에서 대화해도 됩니다. 예를 들어 컴퓨터 브라우저의 Muse 웹(muse.ai)에서 시키면 폰이 움직입니다 |
| **대화형 AI** (피클 등) | 홈 탭에서 **설정 프롬프트 복사**를 눌러 대화창에 붙여 넣습니다. `setup`도 같은 종류의 프롬프트를 출력합니다. AI가 연결하고 승인 링크를 보여 줍니다 |

새 연결은 브라우저에 동의 화면을 열고, 그 화면이 **페어링 코드**를 묻습니다. 코드는 폰 홈 탭에서 **새 AI 연결**을 누르면 나옵니다. 코드는 10분 동안만 보이고 그동안만 통합니다. 그 밖의 시간에는 주소를 알아도 아무도 페어링할 수 없습니다. **코드 대신 폰에서 승인**을 누르고, 화면에 나온 숫자를 폰에서 누를 수도 있습니다.

**USB로 연결하면 승인까지 자동입니다.** `setup --usb`가 30분 동안 이 컴퓨터의 브라우저에만 케이블 승인을 켜 둡니다(브라우저에 짧은 화면이 열립니다). 같은 브라우저의 동의 화면에서 **코드 대신 폰에서 승인**을 누르면 명령이 그 요청 하나를 adb로 승인합니다. 코드도, 폰에서 누를 것도 없습니다. 그때까지 케이블을 꽂아 두세요. 30분이 지나면 `secondphone approve`로 다시 켭니다. 이 길은 adb 셸만 쓸 수 있고 원격 AI는 못 씁니다([보안 모델](../security.md#approval-over-usb)).

- 코드가 만료됐거나 앱을 다시 시작했으면 **새 AI 연결**을 다시 눌러 새 코드를 받습니다.
- 코드를 10번 틀리면 폰에서 직접 풀 때까지 페어링이 잠깁니다.
- 이미 연결된 AI는 이 모든 경우에 그대로 연결돼 있습니다.
