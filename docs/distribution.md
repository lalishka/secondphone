# Distribution

How SecondPhone reaches phones, how a release is made, and how anyone can check that an APK is ours.

## Where to get it

| Channel | Status |
|---|---|
| **[sweetheart-dev.github.io/secondphone/get](https://sweetheart-dev.github.io/secondphone/get/)** | The one address to share. It says to set up over a USB cable (Play Protect blocks a browser install on most phones) and links `releases/latest/download/secondphone.apk` for a phone without Play Protect; it no longer starts the download by itself. The site is [`site/`](../site), built by [`build-site.mjs`](../scripts/build-site.mjs) and published by [`pages.yml`](../.github/workflows/pages.yml): English at `/`, Korean at `/ko/`, and `llms.txt` |
| **GitHub Releases** | The source of every APK. Each release holds `secondphone-vX.Y.Z.apk` (the name installed apps and `setup` look for), the same file as `secondphone.apk`, and `SHA256SUMS.txt` |
| **`npx … setup`** | Downloads from GitHub Releases and refuses any APK whose checksum or signer does not match (`lib/apk.js`) |
| **npm: [`secondphone`](https://www.npmjs.com/package/secondphone)** | The same CLI as `npx github:…`: `npx -y secondphone@X.Y.Z setup`. 0.3.1 was published by hand by the maintainer; later versions are published by [`npm-publish.yml`](../.github/workflows/npm-publish.yml) with provenance after `release.yml` publishes a release. Before it can run, the maintainer adds `sweetheart-dev/secondphone` with `npm-publish.yml` and environment `npm` as a trusted publisher on npmjs.com (package Settings, Trusted Publisher) |
| **Obtainium** | Works today: add `https://github.com/sweetheart-dev/secondphone`. Nothing to submit |
| **IzzyOnDroid** | Not submitted. See [below](#izzyondroid) |
| **F-Droid** | Not submitted. See [below](#f-droid) |
| **Google Play** | Not planned. See [below](#google-play) |

## Installing needs no Developer options

Every permission the app needs is one the owner can grant in Android settings, and the app's **Finish setup** screen opens each screen: the notification permission (`MainActivity.java`, `requestPermissions` for `POST_NOTIFICATIONS`), the accessibility service (`Settings.ACTION_ACCESSIBILITY_SETTINGS`), notification access (`Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS`), the battery-optimization exemption (`Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`) and, on Android 13+, **Allow restricted settings** from App info (`Settings.ACTION_APPLICATION_DETAILS_SETTINGS`). The manifest asks for nothing that only `adb` can grant (no `WRITE_SECURE_SETTINGS`, `DUMP` or `READ_LOGS`).

`adb` only does those same taps faster. What needs a computer with `adb`, and so USB or wireless debugging:

- `setup` itself (it installs over `adb` and grants the permissions with `pm`, `appops`, `settings` and `cmd`, `lib/device.js`)
- `setup --fast`, which sets the three animation scales to 0
- `doctor` and `setup --fix`, which read `dumpsys` to find what keeps the accessibility service from connecting
- `secondphone resume` (the phone's **Resume** button does the same; `phone_resume` only when the owner switched on **Resume by an AI**)

On Android 10 and older, screenshots use MediaProjection, which the owner enables once in the app; no `adb` is involved.

Three things stand in the way on a phone without a computer. **Google Play Protect blocks the install itself** on most phones with Google Play: an app downloaded from a browser, messaging app or file manager that asks for accessibility or notification access is refused with "App blocked to protect your device" and only OK ([Google's developer guidance](https://developers.google.com/android/play-protect/warning-dev-guidance); seen on a Galaxy on 2026-12-21, while the same APK installed over USB). Samsung's **Auto Blocker** blocks installing a file (turn it off for the install). Android 13+ hides accessibility from apps installed from a file until **Allow restricted settings** is chosen. So the recommended install is over USB (`setup --usb`), and the README's no-computer install is marked advanced. Turning off Play Protect's app scanning, and installing through Obtainium, have not been checked on a phone.

## Making a release

Releases are made by [`release.yml`](../.github/workflows/release.yml) and nothing else. No APK built on a personal computer is ever published.

1. In one commit on `main`, set the version: `python3 app/scripts/bump-version.py <patch|minor|X.Y.Z>` (Android manifest, `tsfunnel/mcp.go`, `server.json`, the MCP contract), then the root `package.json`, `package-lock.json`, `lib/core.js` and `app/tests/test_branding.py`. Leave the `#vX.Y.Z` in the docs on the release before: a command that names a version without an approval fails for new users. Add `docs/releases/vX.Y.Z.md`; it becomes the release notes. Add a one-line `fastlane/metadata/android/<locale>/changelogs/<versionCode>.txt` for `en-US` and `ko-KR`.
2. Wait for CI to pass on that commit.
3. `git tag vX.Y.Z && git push origin vX.Y.Z`.
4. When the owner approves the release (`release-approve.mjs approve`, [updates.md](updates.md)), it starts `npm-publish.yml` on the tag, which publishes the same version to npm with provenance. The job runs on a `v*` tag, or on `main` once that tag is out (the `npm` environment accepts nothing else). From `main` it publishes only when `bin/`, `lib/`, `recipes/`, `package.json`, `package-lock.json` and `LICENSE` are byte for byte the tag's, so the package carries the install commands that moved to the new version after approval. It checks the approval against the keys the tree pins and that `package.json` matches, and skips a version npm already has.
   To hold npm back on purpose, do not cancel that run (a cancelled one stays in Deployments as failed). Before approving, run `gh variable set NPM_PUBLISH_HOLD --body true`: the job is skipped and makes no deployment. To publish later, `gh variable delete NPM_PUBLISH_HOLD`, then `gh workflow run npm-publish.yml --ref main` (or `--ref vX.Y.Z`). It works for tags after v0.4.12, because the workflow file comes from the tag.
5. After the approval, change every `#vX.Y.Z` in the docs to the new version in one commit (`README.md`, `README.ko.md`, `AGENTS.md`, `SKILL.md`, `llms.txt`, `docs/`, `skills/`). The tests accept the new version or the one just before it, the same everywhere; CI (`scripts/docs-version.mjs`) fails while the docs are behind an approved release. The website takes its version from `README.md`.

The workflow then:

- refuses to run unless the tag equals every version field and the notes file exists;
- tests the Go core and the JVM tests, builds `libtsfunnel.so` and the APK;
- signs with the key from the `release` environment (below), then refuses to publish unless the APK has exactly one signer whose certificate SHA-256 is `RELEASE_CERT`;
- writes `SHA256SUMS.txt`, creates [build provenance](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations) for both APK names and the sums file with `actions/attest-build-provenance`, and publishes the release as latest.

Every action in the workflows is pinned to a commit SHA. Dependabot (`.github/dependabot.yml`) proposes updates to them and to the Go and npm dependencies monthly; Go modules are locked by `go.sum` and npm by `package-lock.json`.

## The signing key

- **One key, forever.** Android installs an update only over the same signer, and the app's updater and `setup` both pin its certificate. Losing it means no installed phone can ever update; leaking it means anyone can ship an update that installed phones accept.
- Certificate SHA-256: `e87b2d11d37119353118ec86b1f15b22dd37236969fa548594af20812290c923` (`E8:7B:2D:11:…:22:90:C9:23`).
- **In CI:** the repository's `release` environment holds `ANDROID_KEYSTORE_B64`, `ANDROID_KEYSTORE_PASSWORD` and `ANDROID_KEY_ALIAS`. The environment accepts only `v*` tags and `main`, so a pull request or another branch cannot read them.
- **Test builds:** run `release.yml` by hand on `main` (`gh workflow run release.yml --ref main`). It signs the same way and attests the file, but publishes nothing; the APK is a workflow artifact for 30 days, for testing on a phone before a release. The workflow writes the keystore to the runner's temp directory with mode 600 and deletes it after signing.
- **Offline:** the maintainer keeps the PKCS#12 file and its password outside any git repository, as one offline copy on a computer separate from CI and from the Mac that holds the release approval key (key 2). It is never used to build a release; before any copy of the key is deleted, another readable copy is opened and its certificate fingerprint checked.
- If the key leaks: delete the environment secrets, publish an advisory, and treat every later release as a new app (new key, new certificate in `UpdateRules.RELEASE_CERT` and `lib/apk.js`, users reinstall).

## Checking an APK

```sh
# 1. The file is the one the release lists
sha256sum -c SHA256SUMS.txt --ignore-missing

# 2. It is signed with the release certificate (Android SDK build-tools)
apksigner verify --print-certs secondphone-vX.Y.Z.apk | grep 'SHA-256'
#    → e87b2d11d37119353118ec86b1f15b22dd37236969fa548594af20812290c923

# 3. GitHub Actions built it from this repository (GitHub CLI 2.49+)
gh attestation verify secondphone-vX.Y.Z.apk -R sweetheart-dev/secondphone
```

On a phone, [AppVerifier](https://github.com/soupslurpr/AppVerifier) shows the signing certificate of an installed app or an APK file.

## Store channels

### IzzyOnDroid

Requirements ([inclusion policy](https://izzyondroid.org/docs/general/AppInclusionPolicy/)): free licence (MIT: yes), APK attached to tagged GitHub releases (yes), signed with a release key (yes), under 30 MB (about 21 MB: yes), no trackers (none), self-updates opt-in (**Updates** is **Off** in a fresh install; only `setup` over USB turns it on: yes), Fastlane metadata (in [`fastlane/`](../fastlane)).

Blocker: the policy says apps "fully or in part created by generative AI tools" are rejected. Much of SecondPhone was written with AI coding assistants, so a submission would likely be refused. Not submitted; the decision is the maintainer's. Submitting is an issue at [codeberg.org/IzzyOnDroid/repodata](https://codeberg.org/IzzyOnDroid/repodata/issues) and needs a Codeberg account.

### F-Droid

F-Droid builds every app from source on its own servers and expects a Gradle project; SecondPhone builds with a shell script (`app/android-app/build.sh`) and a Go toolchain. To keep our signature (so F-Droid and GitHub copies can update each other), the build must also be reproducible: F-Droid's unsigned build must be byte-identical to ours. Today it is not, because `zip` stores file times. Steps, if it is wanted later:

1. Make `build.sh` reproducible (fixed file times and order, `go build -trimpath -buildid=`), and check two CI builds give identical unsigned APKs.
2. Write an `fdroiddata` recipe using `build.sh`, with `Binaries:` pointing at the GitHub release and `AllowedAPKSigningKeys:` set to the certificate above.
3. Open a request at gitlab.com/fdroid/rfp (needs a GitLab account).

The self-updater is allowed because it is opt-in. The relay at `sp.log8.kr` is open source and self-hostable, so it should at most carry a NonFreeNet-style warning. Not started.

### Google Play

Not planned. Play's [AccessibilityService policy](https://support.google.com/googleplay/android-developer/answer/10964491) does not allow using the accessibility API to autonomously initiate, plan and execute actions, which is what an AI agent driving the phone does; only tools built to help people with disabilities are exempt. A Play build would also have to drop the self-updater (`REQUEST_INSTALL_PACKAGES`). Publishing would put the developer account at risk.
