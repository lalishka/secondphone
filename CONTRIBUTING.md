# Contributing to SecondPhone

Thanks for helping. SecondPhone lets an AI operate a real phone, so we keep changes small, tested and easy to review.

> 한국어로 쓰셔도 됩니다. Issues, discussions and pull requests are welcome in English or Korean.

## Where to start

| You want to | Go to |
| --- | --- |
| Ask how to set it up, or share what you built | [Discussions](https://github.com/sweetheart-dev/secondphone/discussions) |
| Report something that is broken | [New issue → Bug report](https://github.com/sweetheart-dev/secondphone/issues/new/choose) |
| Suggest a feature or a new app recipe | [New issue → Feature request](https://github.com/sweetheart-dev/secondphone/issues/new/choose) |
| Report a security problem | **Not an issue.** See [SECURITY.md](SECURITY.md) |

For anything bigger than a small fix, open an issue or a discussion first so we can agree on the approach before you spend time on it.

## Repository layout

| Folder | What it is | Tests |
| --- | --- | --- |
| `app/` | Android app (Java) and its Go core (`app/tsfunnel`, the MCP server on the phone) | `app/android-app/test.sh`, `cd app/tsfunnel && go test ./...` |
| `relay/` | Pass-through relay server and the client library the phone uses | `cd relay && go test ./...` |
| `bin/`, `lib/`, `recipes/`, `test/` | `npx secondphone` setup CLI and app recipes | `npm test` |
| `docs/` | Docs, images, brand assets, benchmarks | — |

The documents under `app/docs/` come from DroidPod and still describe its Tailscale transport in places. Where they differ, `README.md` and `docs/` describe SecondPhone.

## Making a change

1. Fork, then create a branch from `main`.
2. Keep one change per pull request. Do not mix a fix with refactoring or formatting of unrelated code.
3. Test what matters:
   - Add a test only for behavior that matters (connecting, approval, tokens, protected apps, Pause, updates, a main tool end to end) or for a bug that really happened. It must fail without your change.
   - When a test like it exists, add a line to its table instead of a new test.
   - Do not test wording, colors or how the code is built inside, and delete a feature's tests with the feature.
4. Run the tests for every folder you touched (table above). CI runs them again on your pull request.
5. User-visible text in the app goes through translations: run `python3 app/scripts/check-i18n.py`.
6. Fill in the pull request template.

## Contributions written with AI

AI-assisted pull requests are welcome. This project is built that way too. The rules are the same as for any other change, plus two:

- **Say so** in the pull request (there is a checkbox). Tell us which tool you used.
- **You are responsible for every line.** Read the diff yourself, run the tests yourself, and be ready to answer review questions without pasting them back into a chatbot.

Pull requests that are clearly unreviewed generated code (huge diffs, invented APIs, failing tests, no description) will be closed without a detailed review.

## Never include

- Pairing codes, OAuth tokens, relay keys (`device.key`), `.env` files or signing keys.
- Screenshots that show someone's messages, phone number, email or notifications. Blur them first.
- Changes that weaken the safety model (pairing, scopes, Pause, protected apps, end-to-end TLS through the relay) without discussing it in an issue first.

## Code of conduct

Be kind and assume good intent. See [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

By contributing you agree that your contribution is licensed under the [MIT License](LICENSE).
