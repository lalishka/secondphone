# Claude Code

[English](./claude.md)

추천 길: 어느 네트워크에서든 되고, 로그인은 한 번, 그 뒤는 저절로 갱신됩니다.

1. 등록: `secondphone connect --agent claude` (또는 `--url <MCP URL>`). `claude mcp add --transport http secondphone <url> -s user` 를 실행하고 폰의 OAuth 정보를 확인합니다.
2. 열려 있는 Claude Code 세션에 `/reload-plugins` 를 입력하고(세션이 열려 있는 동안 추가한 서버는 이걸 하기 전까지 안 보입니다. 새 세션은 필요 없습니다) `/mcp` → **secondphone**(두 번째 폰이면 `connect` 가 출력한 `secondphone-2` 같은 이름) → **Authenticate**. 등록 확인은 `claude mcp get secondphone`. _[screenshot: claude-mcp-authenticate]_ <!-- capture: claude-mcp-authenticate -->
3. 브라우저에 폰의 승인 페이지가 열립니다. 폰 홈 탭에서 **새 AI 연결**을 누르고, 나온 코드를 승인 페이지에 입력합니다. 코드는 10분 동안만 쓸 수 있고, 채팅창에 붙여 넣지 않습니다. _[screenshot: consent-page]_ <!-- capture: consent-page -->
4. `claude mcp list` 에 secondphone 이 연결됨으로 나오면 끝. *phone_status 불러 줘* 로 확인합니다.

- **소유자 자동 승인**: 맥 에이전트 키를 폰에 고정하고 정책이 Claude Code 를 허용하면, 소유자 링크 주소(`https://<폰>/k/<열쇠>/mcp`)로 등록합니다. 이후 새 로그인에 코드가 필요 없습니다. 이 주소는 비밀입니다.
- 지우기: `secondphone uninstall --agents` 또는 `claude mcp remove secondphone -s user`.
