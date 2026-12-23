#!/usr/bin/env python3
"""Tests for release-bump.py: a change that ships gets a new version."""

import importlib.util
import pathlib
import unittest

ROOT = pathlib.Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("release_bump", ROOT / "scripts/release-bump.py")
rb = importlib.util.module_from_spec(spec)
spec.loader.exec_module(rb)

SRC = ["android-app/src/dev/sweetheart/secondphone/ScreenTree.java"]


class Shipped(unittest.TestCase):
    def test_what_ships_and_anything_unknown(self):
        paths = SRC + ["android-app/res/values/strings.xml", "android-app/AndroidManifest.xml", "tsfunnel/mcp.go",
                       "tsfunnel/guides/guide.md", "server.json", "core/new.go", "android-app/kotlin/Main.kt"]
        self.assertEqual(rb.shipped(paths), paths)


class Next(unittest.TestCase):
    def test_patch_only_when_all_are(self):
        self.assertEqual(rb.decide([("a", "patch"), ("b", "patch")], [])[0], "patch")
        self.assertEqual(rb.decide([("a", "patch"), ("b", "minor")], [])[0], "minor")
        self.assertEqual(rb.decide([("a", "patch"), ("b", None)], [])[0], "minor")
        self.assertEqual(rb.decide([("a", "patch")], ["tools changed: x"])[0], "minor")
        self.assertEqual(rb.decide([], [])[0], "none")

    def test_versions(self):
        self.assertEqual(rb.next_version("0.7.19", "patch", "0.7.19"), "0.7.20")
        self.assertEqual(rb.next_version("0.7.19", "minor", "0.7.19"), "0.8.0")
        self.assertEqual(rb.next_version("0.7.19", "none", "0.7.19"), "0.7.19")


if __name__ == "__main__":
    unittest.main()
