"""Offline CLI probes for the release workflow's artifact handoff."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory
import unittest


TOOLS = Path(__file__).resolve().parent
VERSION = "0.1.0-beta.42"
APK = f"tau-phone-{VERSION}-142.apk"
DESKTOP = [f"tau-app-{VERSION}-arm64.dmg", *(
    name for target in ("darwin-arm64", "linux-amd64", "linux-arm64")
    for name in (f"tau-app-{VERSION}-{target}.tar.gz", f"update-{target}.json")
)]


class Handoff(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.desktop = self.work / "desktop"
        self.android = self.work / "android"
        self.desktop.mkdir()
        self.android.mkdir()
        for root, names in ((self.desktop, DESKTOP), (self.android, [APK])):
            for name in names:
                (root / name).write_text(name)
        self.desktop_sha = self.digests(DESKTOP)
        self.android_sha = self.digests([APK])

    @staticmethod
    def digests(names):
        return {name: hashlib.sha256(name.encode()).hexdigest() for name in names}

    def cli(self, *args, ok=True, diagnostic=None, **env):
        output = self.work / "output"
        output.write_text("")
        result = subprocess.run(
            [sys.executable, "-B", str(TOOLS / "handoff.py"), *map(str, args)],
            env={**os.environ, "GITHUB_OUTPUT": str(output),
                 "RELEASE_IDENTITY": json.dumps({"version": VERSION, "apk_name": APK}),
                 "DESKTOP_SHA256": json.dumps(self.desktop_sha), "ANDROID_SHA256": json.dumps(self.android_sha),
                 **env}, capture_output=True, text=True,
        )
        if not ok:
            self.assertEqual(result.returncode, 1, result.stderr)
            if diagnostic is None:
                self.assertIn("release handoff:", result.stderr)
            else:
                self.assertEqual(result.stderr, f"release handoff: {diagnostic}\n")
            self.assertEqual(output.read_text(), "")
            return
        self.assertEqual(result.returncode, 0, result.stderr)
        return {key: json.loads(value) for key, value in (
            line.split("=", 1) for line in output.read_text().splitlines())}

    def test_hashes_only_expected_verified_files(self):
        self.assertEqual(self.cli("hash", "desktop", self.desktop, DESKTOP_SHA256=""),
                         {"sha256": self.desktop_sha})
        data = b"\x00\xff" * (512 * 1024) + b"tail"
        (self.android / APK).write_bytes(data)
        self.assertEqual(self.cli("hash", "android", self.android),
                         {"sha256": {APK: hashlib.sha256(data).hexdigest()}})
        diagnostic = f"incorrect verified artifact inventory in {self.android}"
        self.cli("hash", "desktop", self.android, ok=False, diagnostic=diagnostic)
        (self.android / "sidecar").touch()
        self.cli("hash", "android", self.android, ok=False, diagnostic=diagnostic)

    def test_hash_rejects_symlink_empty_and_directory(self):
        path = self.android / APK
        path.unlink()
        diagnostic = f"{APK} must be a nonempty regular file"
        path.symlink_to(self.desktop / DESKTOP[0])
        self.cli("hash", "android", self.android, ok=False, diagnostic=diagnostic)
        path.unlink()
        path.touch()
        self.cli("hash", "android", self.android, ok=False, diagnostic=diagnostic)
        path.unlink()
        path.mkdir()
        self.cli("hash", "android", self.android, ok=False, diagnostic=diagnostic)

    def test_download_must_match_original_bytes(self):
        self.assertEqual(self.cli("check-desktop", self.desktop), {})
        name = f"tau-app-{VERSION}-linux-arm64.tar.gz"
        (self.desktop / name).write_text("x" * len(name))
        self.cli("check-desktop", self.desktop, ok=False,
                 diagnostic=f"{name} is empty or differs from the verified job's SHA-256")
        later = self.desktop / "update-linux-arm64.json"
        later.unlink()
        later.mkdir()
        self.cli("check-desktop", self.desktop, ok=False,
                 diagnostic=f"{name} is empty or differs from the verified job's SHA-256")

    def test_download_requires_exact_inventory_before_checking_bytes(self):
        missing = sorted(DESKTOP)[-2:]
        for name in reversed(missing):
            (self.desktop / name).unlink()
        for name in ("z-extra", "a-extra"):
            (self.desktop / name).touch()
        (self.desktop / DESKTOP[0]).write_bytes(b"")
        self.cli("check-desktop", self.desktop, ok=False,
                 diagnostic=f"artifact inventory differs in {self.desktop}: "
                            f"missing={missing}, extra=['a-extra', 'z-extra']")

    def test_combines_job_outputs_not_files_or_stale_maps(self):
        self.assertEqual(self.cli("combine"), {"sha256": self.desktop_sha | self.android_sha})
        for wrong in ("", "[]", json.dumps(self.desktop_sha | self.android_sha),
                      json.dumps({APK: self.android_sha[APK].upper()}), json.dumps({"old.apk": "a" * 64})):
            with self.subTest(wrong=wrong):
                self.cli("combine", ANDROID_SHA256=wrong, ok=False)


if __name__ == "__main__":
    unittest.main()
