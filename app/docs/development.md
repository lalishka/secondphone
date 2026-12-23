> **Historical upstream documentation.** For the current SecondPhone relay, pairing and security instructions, see the [SecondPhone README](../../README.md).

[DroidPod](../README.md) / [Documentation](../README.md#documentation)

# Developing SecondPhone

## Architecture

```
MCP client (Claude / ChatGPT / Meta Muse / ...)
  │  HTTPS · Streamable HTTP MCP · OAuth 2.0 (PKCE S256 or Device Flow, dynamic client registration)
  ▼
SecondPhone relay (:443)             forwards raw TLS; TLS ends on the phone
  │  Outbound authenticated tunnel    (phone identity and ACME certificate remain on the device)
  ▼
Android phone ── one APK (dev.sweetheart.secondphone)
  ├─ libtsfunnel.so          Go: relay client + ACME, OAuth server, MCP server, webhook sender
  │     ├─ 127.0.0.1:19787   → RPC to the app
  │     └─ 127.0.0.1:19788   ← control from the app: clients, revoke, pause, webhook deliveries
  │        (both sealed with a per-launch secret that never travels: other apps on the phone
  │         can neither call them nor pose as either end)
  └─ BridgeService           foreground service, supervises libtsfunnel.so
        ├─ PhoneAccessibilityService   screen tree, click / type / scroll / wait, screenshot
        └─ NotificationBridgeService   live notifications, inline (RemoteInput) replies, webhook push
```

## Android tests

From the repository root, run `./android-app/test.sh` for JVM and local link tests.
Run `./android-app/test-robolectric.sh` for the activity and service tests. The second
command also requires Maven and the Android build prerequisites below.

## Build from source

Requirements: Go (the version in [`tsfunnel/go.mod`](../tsfunnel/go.mod); older toolchains download it
automatically), JDK 17, and the Android SDK with `platforms;android-36` and `build-tools;36.0.0` (any
installed version from 34 up is picked automatically). No Gradle.

```bash
# 1. Test, then cross-compile the embedded server. CGO must stay off.
cd tsfunnel
go vet ./... && go test -race ./...
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -ldflags="-s -w" -o libtsfunnel.so .

# 2. Build and sign the APK → android-app/build/secondphone.apk
cd ../android-app
./build.sh

# 3. Install (keeps the relay identity, certificate cache and settings on updates)
adb install -r build/secondphone.apk
```

`build.sh` finds the SDK through `ANDROID_HOME` / `ANDROID_SDK_ROOT` (falling back to
`~/Library/Android/sdk` on macOS and `~/Android/Sdk` on Linux) and the JDK through `JAVA_HOME` (falling
back to Homebrew's `openjdk@17` on macOS and the `javac` on your `PATH` elsewhere).

**32-bit ARM (`armeabi-v7a`) devices.** For spare phones running a 32-bit Android build, cross-compile
`tsfunnel` with an Android NDK clang (`android/arm` requires CGO external linking) and pass
`TARGET_ABI=armeabi-v7a` to `build.sh` (which checks that `libtsfunnel.so` matches `TARGET_ABI`):

```bash
cd tsfunnel
CGO_ENABLED=1 GOOS=android GOARCH=arm GOARM=7 \
  CC=<ndk>/toolchains/llvm/prebuilt/<host>/bin/armv7a-linux-androideabi28-clang \
  go build -ldflags="-s -w" -o libtsfunnel.so .

cd ../android-app
TARGET_ABI=armeabi-v7a ./build.sh
```

**Signing.** Without further configuration the APK is signed with a debug key that `build.sh` creates in
`android-app/debug.keystore`. Android only installs an update over an app signed with the same key, so keep
that file. To sign with your own key:

```bash
KEYSTORE_PATH=/path/to/release.keystore KEYSTORE_PASS=... KEY_ALIAS=... KEY_PASS=... ./build.sh
```

## Relay development

The default relay is `relay.sp.log8.kr:443`. Change the relay address in the app settings for self-hosting.
An APK signed with a debug key (what `build.sh` does without `KEYSTORE_PATH`) gets its relay certificate from
Let's Encrypt's staging directory: browsers and AI clients do not trust it. Every fresh install is a new name,
and real certificates for test installs would use up the weekly limit that all phones on the relay share
([docs/relay.md](../../docs/relay.md#certificate-limits)). To use your own build with a real AI, sign it with your own key.
`-X main.relayACMEDirectory=https://acme-staging-v02.api.letsencrypt.org/directory` in the Go linker flags does the
same for any signer. Builds with staging certificates never go to the second authority. `-X main.relaySecondCAOnly=1`
makes a build ask only the second authority, for a real certificate, to check that path on a test phone. The two certificate caches are separate, but the device key is shared; leave the app data
intact when switching builds.

## Sensitive App Guard

The phone owner decides which apps to protect. We do not accept requests or pull requests to add
individual apps, package prefixes or regional catalogs. Apps launch, change packages and disappear.
Tracking those changes worldwide is outside the scope of DroidPod.

Contributions to the picker, rule matching and enforcement are welcome. Test with explicit rules.
The historical list in `DroidPodApplication` exists solely to preserve protection during upgrades.
Keep that snapshot frozen. Fresh installs must start with an empty list.

## Versions and releases

DroidPod uses `MAJOR.MINOR.PATCH`. While the major version is 0, the minor number tells people to look before
they update, and the patch number tells them they need not.

**Patch or minor.** Whoever opens a pull request that changes the app decides, by ticking a box in its
description. Ask three questions. One yes makes it minor:

1. **New?** Can people do something they could not do before: a tool, an option, a setting, a screen, a script
   function?
2. **Breaking?** Could an agent, a saved script or a webhook receiver that works today stop working: a name or a
   meaning changes, something is removed, something accepted is now refused? This covers tool names and arguments,
   result fields, error codes, the script API, the OAuth endpoints and the webhook payload.
3. **Different by default?** Does a default, a permission, or what DroidPod protects or allows change?

| Change | Choice | Why |
| --- | --- | --- |
| Certificates could not be issued over mobile data (#27) | Patch | It now does what the docs say |
| Custom editors are accepted in `ime_fallback` (#41) | Patch | A case that should have worked |
| Spanish translation (#28) | Patch | More of what is there |
| A result gets one more field, or an error gets its own code | Patch | Nobody has to change anything |
| The owner can choose the protected apps (#40) | Minor | New (1) |
| A tool gets an option (#34) | Minor | New (1) |
| `id` becomes `node_id`, unknown arguments are refused (#37) | Minor | Breaking (2) |
| `wake` opens a lock screen that needs no PIN (#45) | Minor | Different by default (3) |

When a pull request does both, or you are not sure, it is minor: a number that is too high does no harm. Docs,
tests and CI alone need no choice. `1.0.0` is never picked automatically. It comes when the names in question 2
are stable enough to promise, and after testing on more than a few devices.

The `release-choice` check ([`release-choice.yml`](../.github/workflows/release-choice.yml)) fails until one box
is ticked, and `main` takes no commit without it. It also fails a patch that changes the recorded tools, MCP
resources or capabilities, Android permissions or SDK levels
([`scripts/release-bump.py`](../scripts/release-bump.py)). It cannot tell whether the answer is right otherwise,
so review the choice like the code.

**Releasing.** Push a `vX.Y.Z` tag on a `main` commit that sets that version everywhere;
[`release.yml`](../../.github/workflows/release.yml) tests, builds, signs, attests and publishes it. The steps
and the signing key's custody are in [docs/distribution.md](../../docs/distribution.md#making-a-release).

Fixes go into the next release only; older versions get no updates of their own.

**What installed apps rely on.** `Updater` and `UpdateRules` in the app read releases without asking an API, so
these must stay as they are, or phones already out there stop finding updates:

- The newest full release is at `releases/latest` and its tag is `vX.Y.Z`.
- It holds `secondphone-<tag>.apk` (`arm64-v8a`) and `SHA256SUMS.txt`, which lists it. `secondphone.apk`, the
  same file under a fixed name, is what `releases/latest/download/secondphone.apk` and the Pages `/get/` link serve.
- `versionName` is the tag without `v`, and `versionCode` is higher than in every earlier release.
- It is signed with the same key, whose certificate is `UpdateRules.RELEASE_CERT`. Android installs an update
  only over the same signature, so without that key no installed copy can be updated: keep a backup of it.

A copy signed with any other key, such as your own build, shows that it cannot update itself.

**CI and signing.** [`ci.yml`](../../.github/workflows/ci.yml) vets, tests and builds a debug-signed `arm64-v8a`
APK on every push and pull request to `main`. Only [`release.yml`](../../.github/workflows/release.yml) signs with the
release key, which lives in the `release` environment's secrets (`ANDROID_KEYSTORE_B64`, `ANDROID_KEYSTORE_PASSWORD`,
`ANDROID_KEY_ALIAS`) and is usable only from a `v*` tag. Never publish an APK built on your own computer.
