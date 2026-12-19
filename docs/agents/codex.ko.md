# Codex CLI

[English](./codex.md)

1. 등록: `secondphone connect --agent codex` → `codex mcp add secondphone --url <url>` (`~/.codex/config.toml` 에 기록).
2. 로그인: `codex mcp login secondphone`. 폰 홈 탭에서 **새 AI 연결**을 누르고, 나온 코드를 승인 페이지에 입력합니다. 코드는 10분 동안만 쓸 수 있고, 채팅창에 붙여 넣지 않습니다. _[screenshot: codex-login]_ <!-- capture: codex-login -->
3. 확인: `codex mcp list`, phone_status 호출.

- 지우기: `codex mcp remove secondphone`.
