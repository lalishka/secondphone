# Antigravity CLI (agy)

[English](./agy.md)

1. 등록: `secondphone connect --agent agy` → `agy mcp add --type http secondphone <url>` (`~/.gemini/config/mcp_config.json`).
2. agy 에서 phone_status 를 부탁합니다. 로그인 페이지가 열리면: 폰 홈 탭에서 **새 AI 연결**을 누르고, 나온 코드를 승인 페이지에 입력합니다. 코드는 10분 동안만 쓸 수 있고, 채팅창에 붙여 넣지 않습니다. _[screenshot: agy-signin]_ <!-- capture: agy-signin -->
3. 401 만 나오고 로그인이 안 열리면 그 agy 버전은 MCP OAuth 를 아직 못 합니다. `secondphone connect --agent pickle` 의 안내문을 대신 씁니다.

- 지우기: `agy mcp remove secondphone`.
