#!/usr/bin/env python3
"""Check the standalone app identity and safe release defaults."""
from pathlib import Path
import unittest
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[1]
ANDROID = ROOT / "android-app"
NS = "{http://schemas.android.com/apk/res/android}"


class BrandingTest(unittest.TestCase):
    def test_manifest_uses_own_package_and_version(self) -> None:
        manifest = ET.parse(ANDROID / "AndroidManifest.xml").getroot()
        self.assertEqual(manifest.attrib["package"], "dev.sweetheart.secondphone")
        self.assertEqual(manifest.attrib[NS + "versionName"], "0.6.0")
        self.assertEqual(manifest.attrib[NS + "versionCode"], "30")
        self.assertNotIn("Tailscale", (ANDROID / "AndroidManifest.xml").read_text())
        self.assertEqual(manifest.attrib[NS + "allowBackup"] if NS + "allowBackup" in manifest.attrib else
                         manifest.find("application").attrib[NS + "allowBackup"], "false")

    def test_general_automation_does_not_claim_assistive_status(self) -> None:
        manifest = ET.parse(ANDROID / "AndroidManifest.xml").getroot()
        metadata = manifest.find(
            "application/service/meta-data[@" + NS + "name='android.accessibilityservice']"
        )
        self.assertIsNotNone(metadata)
        resource = metadata.attrib[NS + "resource"].removeprefix("@")
        config = ET.parse(ANDROID / "res" / (resource + ".xml")).getroot()
        self.assertEqual(config.get(NS + "isAccessibilityTool", "false"), "false")

    def test_app_label_survives_without_resources(self) -> None:
        # Play Protect names an app it has not installed from the manifest alone. A label that is a resource
        # reference cannot be read there, so Android falls back to the application class name
        # (dev.sweetheart.secondphone.DroidPodApplication, seen on a Galaxy on 2026-12-21). A plain label is
        # shown as is; the launcher entry keeps the translated name.
        manifest = ET.parse(ANDROID / "AndroidManifest.xml").getroot()
        app = manifest.find("application")
        self.assertEqual(app.attrib[NS + "label"], "SecondPhone")
        launcher = [a for a in app.findall("activity")
                    if a.find("intent-filter/category[@" + NS + "name='android.intent.category.LAUNCHER']") is not None]
        self.assertEqual(len(launcher), 1)
        self.assertEqual(launcher[0].attrib[NS + "label"], "@string/app_name")

    def test_updater_defaults_off_and_our_release_origin(self) -> None:
        prefs = ANDROID / "src/dev/sweetheart/secondphone/Prefs.java"
        text = prefs.read_text()
        self.assertIn("getBoolean(KEY_UPDATE_CHECKS, false)", text)
        # Agents may update unless the owner turns it off (owner decision 2026-12-22).
        self.assertIn("getBoolean(KEY_AGENT_UPDATES, true)", text)
        update = (prefs.parent / "UpdateRules.java").read_text()
        self.assertIn("https://github.com/sweetheart-dev/secondphone/releases", update)
        self.assertNotIn("https://github.com/HyunSeob/droidpod/releases", update)


if __name__ == "__main__":
    unittest.main()
