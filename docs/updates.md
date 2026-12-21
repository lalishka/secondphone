# Updates: the app and the relay

## How a phone gets a new version

| Way | Default | What happens |
| --- | --- | --- |
| `setup --usb` again from a computer | Always available | `adb install -r` over the cable after checking the release signing certificate (`lib/device.js`). Data, the phone's address, paired AIs and accessibility stay |
| **Look for new versions** (Settings → Updates) | **Off** | Once a day the app asks GitHub which release is the latest and notifies the owner. GitHub sees the phone's IP address and nothing else |
| **Let agents update SecondPhone** (Settings → Updates) | **Off** | An agent that may control the phone hears about a new version and can install it: always the latest official release, never a file of its choosing |

The in-app updater (`Updater.java`) downloads the release APK, checks that its signer is the release certificate (`UpdateRules.RELEASE_CERT`) and installs it with a `PackageInstaller` session. Android itself also refuses an update from any other signer.

Both switches are off by default because the self-updater must be opt-in for IzzyOnDroid ([distribution.md](distribution.md)). Today nothing in setup mentions them: the first-run checklist ends when its five steps are done (`MainUi.java`, `markSetupCompleted`), and `setup` does not print them either. A phone set up and left alone therefore never hears about a new version.

### Proposed (app code, not changed here)

1. When the first-run checklist completes, show one card on Home: "Get told about new versions? (asks GitHub once a day)" with **Turn on** and **Not now**. **Turn on** sets **Look for new versions**; neither button touches **Let agents update SecondPhone**. It stays opt-in, so IzzyOnDroid's rule holds.
2. At the end of `setup`, print one line: "To hear about new versions on the phone: Settings → Updates → Look for new versions."
3. `doctor` reports the installed version against the latest release, so a computer-side check exists without the switch.

## Does accessibility survive an update?

**Yes, for an in-place update with the same signer**, by the Android framework source:

- An update over an existing install arrives as `ACTION_PACKAGE_REMOVED` with `EXTRA_REPLACING`, which `PackageMonitor` turns into `onPackageUpdateStarted`, not `onPackageRemoved` ([PackageMonitor.java](https://android.googlesource.com/platform/frameworks/base/+/refs/heads/main/core/java/com/android/internal/content/PackageMonitor.java)).
- In [AccessibilityManagerService.java](https://android.googlesource.com/platform/frameworks/base/+/refs/heads/main/services/accessibility/java/com/android/server/accessibility/AccessibilityManagerService.java), only `onPackageRemoved` (an uninstall) and a force stop remove a service from `Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES`. `onPackageUpdateFinished` reloads the installed services and binds "new versions of them" again.

So the service stays enabled and is bound again once the update finishes. What loses them: uninstalling first, or installing a copy signed by another key (Android refuses that as an update). Updates through `setup --usb` and the in-app updater are in place.

Restricted settings (Android 13+) block *turning on* accessibility for an app installed outside a store-style installer; they do not switch off a service that is already on. The in-app updater uses a `PackageInstaller` session.

**Not yet checked on a device (owner's turn):** on the Galaxy (sp1), with accessibility on, update from v0.3.2 to v0.3.3 with `setup --usb`, then check that Settings → Accessibility still shows SecondPhone on and that an AI's `phone_status` works without any step on the phone. Manufacturers can change framework behaviour, so this is the check that counts.

## Relay and old apps

The relay forwards encrypted bytes and never sees MCP, so a relay update never needs an app update. It accepts one tunnel protocol, version 1, which every release from v0.1.0 to v0.3.3 speaks. Details and the rule for a future protocol change: [relay.md](relay.md#which-app-versions-a-relay-accepts). Relay restarts drop no calls: [relay.md](relay.md#update-a-running-relay-without-dropping-calls).
