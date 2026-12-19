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
        self.assertEqual(manifest.attrib[NS + "versionName"], "0.3.0")
        self.assertEqual(manifest.attrib[NS + "versionCode"], "4")
        self.assertNotIn("Tailscale", (ANDROID / "AndroidManifest.xml").read_text())
        self.assertEqual(manifest.attrib[NS + "allowBackup"] if NS + "allowBackup" in manifest.attrib else
                         manifest.find("application").attrib[NS + "allowBackup"], "false")

    def test_app_label_and_locales(self) -> None:
        default = ET.parse(ANDROID / "res/values/strings.xml").getroot()
        self.assertEqual(default.find("string[@name='app_name']").text, "SecondPhone")
        korean = ET.parse(ANDROID / "res/values-ko/strings.xml").getroot()
        self.assertEqual(korean.find("string[@name='app_name']").text, "세컨폰")

    def test_updater_defaults_off_and_our_release_origin(self) -> None:
        prefs = ANDROID / "src/dev/sweetheart/secondphone/Prefs.java"
        text = prefs.read_text()
        self.assertIn("DEFAULT_HOSTNAME = \"secondphone\"", text)
        self.assertIn("getBoolean(KEY_UPDATE_CHECKS, false)", text)
        self.assertIn("getBoolean(KEY_AGENT_UPDATES, false)", text)
        update = (prefs.parent / "UpdateRules.java").read_text()
        self.assertIn("https://github.com/sweetheart-dev/secondphone/releases", update)
        self.assertNotIn("https://github.com/HyunSeob/droidpod/releases", update)


if __name__ == "__main__":
    unittest.main()
