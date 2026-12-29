"""The files of a release of the app, and the installer that reads them."""

import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
NAMES = [
    "Veronica-windows-x64-setup.exe",
    "Veronica-linux-x86_64.AppImage",
    "Veronica-macos.app.tar.gz",
]


def folder(signed=True):
    out = pathlib.Path(tempfile.mkdtemp())
    for name in NAMES:
        (out / name).write_text("#!/bin/sh\nexit 0\n")
        if signed:
            (out / (name + ".sig")).write_text("assinatura de " + name + "\n")
    (out / "Veronica-macos.dmg").write_text("dmg")
    return out


def release(out, version="1.2.3"):
    return subprocess.run(
        [sys.executable, HERE / "app_release.py", out, version, "https://exemplo/v1"],
        capture_output=True,
        text=True,
    )


class Release(unittest.TestCase):
    def test_latest_json_names_each_platform_with_its_signature(self):
        out = folder()
        done = release(out)
        self.assertEqual(done.returncode, 0, done.stderr)
        latest = json.loads((out / "latest.json").read_text())
        self.assertEqual(latest["version"], "1.2.3")
        platforms = latest["platforms"]
        self.assertEqual(sorted(platforms), ["darwin-aarch64", "darwin-x86_64", "linux-x86_64", "windows-x86_64"])
        self.assertEqual(platforms["windows-x86_64"]["url"], "https://exemplo/v1/" + NAMES[0])
        self.assertEqual(platforms["linux-x86_64"]["signature"], "assinatura de " + NAMES[1])
        self.assertEqual(platforms["darwin-aarch64"], platforms["darwin-x86_64"])
        sums = (out / "SHA256SUMS").read_text()
        self.assertIn("  Veronica-macos.dmg\n", sums)
        self.assertNotIn(".sig", sums)

    def test_nothing_is_published_without_a_signature(self):
        out = folder(signed=False)
        done = release(out)
        self.assertNotEqual(done.returncode, 0)
        self.assertFalse((out / "latest.json").exists())

    def test_a_version_that_is_not_one_is_refused(self):
        self.assertNotEqual(release(folder(), "v1.2").returncode, 0)


class Install(unittest.TestCase):
    def install(self, out):
        home = tempfile.mkdtemp()
        env = {"PATH": os.environ["PATH"], "HOME": home, "VERONICA_DOWNLOAD_BASE": out.as_uri()}
        done = subprocess.run(["sh", HERE.parent / "install.sh"], env=env, capture_output=True, text=True)
        return done, pathlib.Path(home) / ".local/bin/veronica"

    @unittest.skipUnless(sys.platform == "linux" and os.uname().machine == "x86_64", "the AppImage is of x86_64 Linux")
    def test_it_installs_what_was_published_and_refuses_what_differs(self):
        out = folder()
        self.assertEqual(release(out).returncode, 0)
        done, program = self.install(out)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertTrue(os.access(program, os.X_OK))
        (out / NAMES[1]).write_text("outro")
        done, program = self.install(out)
        self.assertNotEqual(done.returncode, 0)
        self.assertFalse(program.exists())


if __name__ == "__main__":
    unittest.main()
